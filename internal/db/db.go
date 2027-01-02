// Package db persists sessions, conversation history, pins, and pre-edit snapshots.
package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Store owns a SQLite connection. Close it when no longer needed.
type Store struct{ db *sql.DB }

type Session struct {
	ID        string
	Title     string
	CreatedAt string
}
type Message struct {
	ID        int64
	SessionID string
	Turn      int64
	Role      string
	Content   string
	Metadata  string
	CreatedAt string
}

// CompactionState stores the latest persisted compaction checkpoint so a
// resumed session restores the compacted conversation instead of replaying
// pre-compaction history. ThroughMessageID marks the last DB message included
// in MessagesJSON; later messages are appended on load.
type CompactionState struct {
	SessionID        string
	Summary          string
	ThroughMessageID int64
	MessagesJSON     string
	UpdatedAt        string
}
type Pin struct {
	ID        int64
	SessionID string
	Content   string
	CreatedAt string
}

// Snapshot stores the state before the first modification of a path in a turn.
// Exists distinguishes an absent file from an existing empty file. Mode is its
// original os.FileMode permission bits; Content is the original file data.
type Snapshot struct {
	SessionID string
	Turn      int64
	Path      string
	Exists    bool
	Mode      uint32
	Content   []byte
}

// prepareDBFile creates the database file with restricted permissions before
// SQLite opens it, and tightens an existing file back to mode 0600.
func prepareDBFile(path string) error {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") {
		return nil
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create database directory: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("prepare database file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close database file: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return fmt.Errorf("restrict database file: %w", err)
	}
	return nil
}

// Open opens or creates a store at path. Use ":memory:" for an in-memory store.
// A single connection keeps foreign key enforcement and in-memory databases consistent.
func Open(path string) (*Store, error) {
	if err := prepareDBFile(path); err != nil {
		return nil, err
	}
	d, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	const schema = `PRAGMA foreign_keys = ON;
 PRAGMA busy_timeout = 5000;
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), role TEXT NOT NULL, content TEXT NOT NULL, metadata TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS messages_session ON messages(session_id,id);
 CREATE TABLE IF NOT EXISTS pins (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS pins_session ON pins(session_id,id);
 CREATE TABLE IF NOT EXISTS file_snapshots (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), path TEXT NOT NULL, file_exists INTEGER NOT NULL CHECK(file_exists IN (0,1)), mode INTEGER NOT NULL, content BLOB NOT NULL, PRIMARY KEY(session_id,turn,path));
 CREATE TABLE IF NOT EXISTS session_state (session_id TEXT PRIMARY KEY NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, compacted_summary TEXT NOT NULL DEFAULT '', through_message_id INTEGER NOT NULL DEFAULT 0, compacted_messages TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));`
	if _, err = d.Exec(schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	// Additive, idempotent migration for databases created before structured
	// message metadata existed.
	if err = ensureColumn(d, "messages", "metadata", "TEXT NOT NULL DEFAULT ''"); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate messages metadata: %w", err)
	}
	return &Store{db: d}, nil
}
func ensureColumn(d *sql.DB, table, column, definition string) error {
	rows, err := d.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = d.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) CreateSession(id, title string) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id,title) VALUES (?,?)`, id, title)
	return err
}
func (s *Store) GetSession(id string) (Session, error) {
	var v Session
	err := s.db.QueryRow(`SELECT id,title,created_at FROM sessions WHERE id=?`, id).Scan(&v.ID, &v.Title, &v.CreatedAt)
	return v, err
}
func (s *Store) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id,title,created_at FROM sessions ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var v Session
		if err = rows.Scan(&v.ID, &v.Title, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateSessionTitle changes a session's display title.
func (s *Store) UpdateSessionTitle(id, title string) error {
	res, err := s.db.Exec(`UPDATE sessions SET title=? WHERE id=?`, title, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteSession removes a session and all of its owned rows atomically. The
// explicit child deletes keep cleanup reliable even if a connection was opened
// without foreign-key enforcement.
func (s *Store) DeleteSession(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, query := range []string{
		`DELETE FROM session_state WHERE session_id=?`,
		`DELETE FROM file_snapshots WHERE session_id=?`,
		`DELETE FROM pins WHERE session_id=?`,
		`DELETE FROM messages WHERE session_id=?`,
		`DELETE FROM sessions WHERE id=?`,
	} {
		if _, err := tx.Exec(query, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteAllSessions removes every session and its owned rows atomically,
// returning the number of deleted sessions.
func (s *Store) DeleteAllSessions() (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, query := range []string{
		`DELETE FROM session_state`,
		`DELETE FROM file_snapshots`,
		`DELETE FROM pins`,
		`DELETE FROM messages`,
	} {
		if _, err := tx.Exec(query); err != nil {
			return 0, err
		}
	}
	res, err := tx.Exec(`DELETE FROM sessions`)
	if err != nil {
		return 0, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}
func (s *Store) AddMessage(sessionID string, turn int64, role, content string) (int64, error) {
	return s.AddStructuredMessage(sessionID, turn, role, content, "")
}

// StoredMessage is a structured transcript row ready for insertion. Metadata
// carries the serialized provider message when available.
type StoredMessage struct {
	Role     string
	Content  string
	Metadata string
}

// AddStructuredMessage persists a message plus optional JSON metadata (for
// example a serialized provider.Message carrying tool calls/results).
func (s *Store) AddStructuredMessage(sessionID string, turn int64, role, content, metadata string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO messages(session_id,turn,role,content,metadata) VALUES (?,?,?,?,?)`, sessionID, turn, role, content, metadata)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// AddStructuredMessages atomically persists a batch of transcript rows in
// order. It is used to keep an assistant tool-call message and its matching
// tool-result message (or placeholder results) consistent across crashes.
func (s *Store) AddStructuredMessages(sessionID string, turn int64, msgs []StoredMessage) ([]int64, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	ids := make([]int64, 0, len(msgs))
	for _, msg := range msgs {
		r, err := tx.Exec(`INSERT INTO messages(session_id,turn,role,content,metadata) VALUES (?,?,?,?,?)`, sessionID, turn, msg.Role, msg.Content, msg.Metadata)
		if err != nil {
			return nil, err
		}
		id, err := r.LastInsertId()
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}
func (s *Store) Messages(sessionID string) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id,session_id,turn,role,content,metadata,created_at FROM messages WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var v Message
		var metadata sql.NullString
		if err = rows.Scan(&v.ID, &v.SessionID, &v.Turn, &v.Role, &v.Content, &metadata, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.Metadata = metadata.String
		out = append(out, v)
	}
	return out, rows.Err()
}

// SessionMessageCount returns the number of persisted transcript rows for a
// session (including tool summary rows).
func (s *Store) SessionMessageCount(sessionID string) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE session_id=?`, sessionID).Scan(&count)
	return count, err
}

// MaxMessageID returns the highest message ID for a session (0 if empty).
func (s *Store) MaxMessageID(sessionID string) (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRow(`SELECT MAX(id) FROM messages WHERE session_id=?`, sessionID).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id.Int64, nil
}

// SaveCompaction upserts the latest compaction checkpoint for a session.
func (s *Store) SaveCompaction(state CompactionState) error {
	_, err := s.db.Exec(`INSERT INTO session_state(session_id,compacted_summary,through_message_id,compacted_messages,updated_at)
 VALUES (?,?,?,?,strftime('%Y-%m-%dT%H:%M:%fZ','now'))
 ON CONFLICT(session_id) DO UPDATE SET compacted_summary=excluded.compacted_summary, through_message_id=excluded.through_message_id, compacted_messages=excluded.compacted_messages, updated_at=excluded.updated_at`,
		state.SessionID, state.Summary, state.ThroughMessageID, state.MessagesJSON)
	return err
}

// LoadCompaction returns the persisted compaction checkpoint for a session.
// It returns sql.ErrNoRows when the session has never been compacted.
func (s *Store) LoadCompaction(sessionID string) (CompactionState, error) {
	var st CompactionState
	err := s.db.QueryRow(`SELECT session_id,compacted_summary,through_message_id,compacted_messages,updated_at FROM session_state WHERE session_id=?`, sessionID).
		Scan(&st.SessionID, &st.Summary, &st.ThroughMessageID, &st.MessagesJSON, &st.UpdatedAt)
	return st, err
}
func (s *Store) AddPin(sessionID, content string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO pins(session_id,content) VALUES (?,?)`, sessionID, content)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (s *Store) Pins(sessionID string) ([]Pin, error) {
	rows, err := s.db.Query(`SELECT id,session_id,content,created_at FROM pins WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pin
	for rows.Next() {
		var v Pin
		if err = rows.Scan(&v.ID, &v.SessionID, &v.Content, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) DeletePin(sessionID string, id int64) error {
	_, err := s.db.Exec(`DELETE FROM pins WHERE session_id=? AND id=?`, sessionID, id)
	return err
}

// SaveSnapshot retains the first snapshot for a path in a turn, even if saved again.
func (s *Store) SaveSnapshot(v Snapshot) error {
	content := v.Content
	if content == nil {
		content = []byte{}
	}
	_, err := s.db.Exec(`INSERT INTO file_snapshots(session_id,turn,path,file_exists,mode,content) VALUES (?,?,?,?,?,?) ON CONFLICT(session_id,turn,path) DO NOTHING`, v.SessionID, v.Turn, v.Path, v.Exists, v.Mode, content)
	return err
}

// Snapshots returns all original file states for one turn, ordered by path.
func (s *Store) Snapshots(sessionID string, turn int64) ([]Snapshot, error) {
	rows, err := s.db.Query(`SELECT session_id,turn,path,file_exists,mode,content FROM file_snapshots WHERE session_id=? AND turn=? ORDER BY path`, sessionID, turn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		var v Snapshot
		if err = rows.Scan(&v.SessionID, &v.Turn, &v.Path, &v.Exists, &v.Mode, &v.Content); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteSnapshots removes a turn's snapshots after a successful rollback.
func (s *Store) DeleteSnapshots(sessionID string, turn int64) error {
	_, err := s.db.Exec(`DELETE FROM file_snapshots WHERE session_id=? AND turn=?`, sessionID, turn)
	return err
}

// SnapshotTurns lists undoable turns from newest to oldest.
func (s *Store) SnapshotTurns(sessionID string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT DISTINCT turn FROM file_snapshots WHERE session_id=? ORDER BY turn DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var turn int64
		if err = rows.Scan(&turn); err != nil {
			return nil, err
		}
		out = append(out, turn)
	}
	return out, rows.Err()
}
