// Package db persists sessions, conversation history, pins, and pre-edit snapshots.
package db

import (
	"database/sql"
	"fmt"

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
	CreatedAt string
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

// Open opens or creates a store at path. Use ":memory:" for an in-memory store.
// A single connection keeps foreign key enforcement and in-memory databases consistent.
func Open(path string) (*Store, error) {
	d, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	const schema = `PRAGMA foreign_keys = ON;
 PRAGMA busy_timeout = 5000;
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), role TEXT NOT NULL, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS messages_session ON messages(session_id,id);
 CREATE TABLE IF NOT EXISTS pins (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS pins_session ON pins(session_id,id);
 CREATE TABLE IF NOT EXISTS file_snapshots (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), path TEXT NOT NULL, file_exists INTEGER NOT NULL CHECK(file_exists IN (0,1)), mode INTEGER NOT NULL, content BLOB NOT NULL, PRIMARY KEY(session_id,turn,path));`
	if _, err = d.Exec(schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	return &Store{db: d}, nil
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
func (s *Store) DeleteSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id=?`, id)
	return err
}
func (s *Store) AddMessage(sessionID string, turn int64, role, content string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO messages(session_id,turn,role,content) VALUES (?,?,?,?)`, sessionID, turn, role, content)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (s *Store) Messages(sessionID string) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id,session_id,turn,role,content,created_at FROM messages WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var v Message
		if err = rows.Scan(&v.ID, &v.SessionID, &v.Turn, &v.Role, &v.Content, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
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
