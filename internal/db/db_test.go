package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStorePersistenceAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apollo.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err = s.CreateSession(id, "title "+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.AddMessage("missing", 1, "user", "bad"); err == nil {
		t.Fatal("foreign key accepted missing session")
	}
	if _, err = s.AddMessage("a", 1, "user", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddMessage("a", 1, "assistant", "second"); err != nil {
		t.Fatal(err)
	}
	pin, err := s.AddPin("a", "remember")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeletePin("b", pin); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 1, Path: "x", Exists: true, Mode: 0600, Content: []byte("original")}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 1, Path: "x", Exists: true, Content: []byte("changed")}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 2, Path: "new", Exists: false}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	session, err := s.GetSession("a")
	if err != nil || session.Title != "title a" || session.CreatedAt == "" {
		t.Fatalf("session: %+v %v", session, err)
	}
	sessions, err := s.ListSessions()
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions: %+v %v", sessions, err)
	}
	messages, err := s.Messages("a")
	if err != nil || len(messages) != 2 || messages[0].Content != "first" || messages[1].Content != "second" {
		t.Fatalf("messages: %+v %v", messages, err)
	}
	pins, err := s.Pins("a")
	if err != nil || len(pins) != 1 || pins[0].ID != pin {
		t.Fatalf("pins: %+v %v", pins, err)
	}
	snaps, err := s.Snapshots("a", 1)
	if err != nil || len(snaps) != 1 || string(snaps[0].Content) != "original" || snaps[0].Mode != 0600 || !snaps[0].Exists {
		t.Fatalf("snapshots: %+v %v", snaps, err)
	}
	snaps, err = s.Snapshots("a", 2)
	if err != nil || len(snaps) != 1 || snaps[0].Exists || len(snaps[0].Content) != 0 {
		t.Fatalf("absent snapshot: %+v %v", snaps, err)
	}
	turns, err := s.SnapshotTurns("a")
	if err != nil || !reflect.DeepEqual(turns, []int64{2, 1}) {
		t.Fatalf("turns: %v %v", turns, err)
	}
	if err = s.DeleteSnapshots("a", 1); err != nil {
		t.Fatal(err)
	}
	turns, err = s.SnapshotTurns("a")
	if err != nil || !reflect.DeepEqual(turns, []int64{2}) {
		t.Fatalf("remaining turns: %v %v", turns, err)
	}
	if err = s.DeleteSession("a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetSession("a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted session: %v", err)
	}
	messages, err = s.Messages("a")
	if err != nil || len(messages) != 0 {
		t.Fatalf("cascade messages: %v %v", messages, err)
	}
	pins, err = s.Pins("a")
	if err != nil || len(pins) != 0 {
		t.Fatalf("cascade pins: %v %v", pins, err)
	}
	snaps, err = s.Snapshots("a", 2)
	if err != nil || len(snaps) != 0 {
		t.Fatalf("cascade snapshots: %v %v", snaps, err)
	}
}

func TestMemoryStoreConstraints(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateSession("s", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSession("s", ""); err == nil {
		t.Fatal("duplicate session accepted")
	}
	if _, err = s.AddMessage("s", -1, "user", "x"); err == nil {
		t.Fatal("negative turn accepted")
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "missing", Path: "x"}); err == nil {
		t.Fatal("orphan snapshot accepted")
	}
	pin, err := s.AddPin("s", "x")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeletePin("s", pin); err != nil {
		t.Fatal(err)
	}
	pins, err := s.Pins("s")
	if err != nil || len(pins) != 0 {
		t.Fatalf("delete pin: %v %v", pins, err)
	}
}

func TestAddStructuredMessagesIsTransactional(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateSession("s", "title"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_bad_role BEFORE INSERT ON messages WHEN NEW.content = 'fail' BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, err = s.AddStructuredMessages("s", 1, []StoredMessage{
		{Role: "assistant", Content: "ok", Metadata: `{"kind":"provider_message"}`},
		{Role: "tool", Content: "fail"},
	})
	if err == nil {
		t.Fatal("expected batch insert failure")
	}
	if msgs, err := s.Messages("s"); err != nil || len(msgs) != 0 {
		t.Fatalf("failed batch was not rolled back: msgs=%+v err=%v", msgs, err)
	}
	ids, err := s.AddStructuredMessages("s", 1, []StoredMessage{
		{Role: "assistant", Content: "ok", Metadata: `{"kind":"provider_message"}`},
		{Role: "tool", Content: "done", Metadata: `{"kind":"provider_message"}`},
	})
	if err != nil || len(ids) != 2 || ids[0] >= ids[1] {
		t.Fatalf("batch insert failed: ids=%v err=%v", ids, err)
	}
}

func TestDeleteSessionCleanupTitleAndDeleteAll(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"a", "b"} {
		if err := s.CreateSession(id, "New session"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddMessage(id, 1, "user", "hello "+id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddPin(id, "pin "+id); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveSnapshot(Snapshot{SessionID: id, Turn: 1, Path: "f.txt", Exists: false}); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveCompaction(CompactionState{SessionID: id, Summary: "sum", ThroughMessageID: 1, MessagesJSON: "[]"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpdateSessionTitle("a", "Renamed"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSession("a"); err != nil || got.Title != "Renamed" {
		t.Fatalf("title update: session=%+v err=%v", got, err)
	}
	if err := s.UpdateSessionTitle("missing", "x"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing title target, got %v", err)
	}

	if err := s.DeleteSession("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession("a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("session a still exists: %v", err)
	}
	if msgs, err := s.Messages("a"); err != nil || len(msgs) != 0 {
		t.Fatalf("messages not deleted: %+v %v", msgs, err)
	}
	if pins, err := s.Pins("a"); err != nil || len(pins) != 0 {
		t.Fatalf("pins not deleted: %+v %v", pins, err)
	}
	if snaps, err := s.Snapshots("a", 1); err != nil || len(snaps) != 0 {
		t.Fatalf("snapshots not deleted: %+v %v", snaps, err)
	}
	if _, err := s.LoadCompaction("a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("compaction state not deleted: %v", err)
	}

	// Session b must be untouched by deleting a.
	if _, err := s.GetSession("b"); err != nil {
		t.Fatalf("sibling session b affected: %v", err)
	}
	count, err := s.DeleteAllSessions()
	if err != nil || count != 1 {
		t.Fatalf("DeleteAllSessions count=%d err=%v", count, err)
	}
	if sessions, err := s.ListSessions(); err != nil || len(sessions) != 0 {
		t.Fatalf("sessions remain after delete-all: %+v %v", sessions, err)
	}
	if msgs, _ := s.Messages("b"); len(msgs) != 0 {
		t.Fatalf("messages remain after delete-all: %+v", msgs)
	}
	if pins, _ := s.Pins("b"); len(pins) != 0 {
		t.Fatalf("pins remain after delete-all: %+v", pins)
	}
	if snaps, _ := s.Snapshots("b", 1); len(snaps) != 0 {
		t.Fatalf("snapshots remain after delete-all: %+v", snaps)
	}
	if _, err := s.LoadCompaction("b"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("compaction state remains after delete-all: %v", err)
	}
	count, err = s.DeleteAllSessions()
	if err != nil || count != 0 {
		t.Fatalf("empty delete-all count=%d err=%v", count, err)
	}
}

func TestOpenMigratesLegacyMessagesSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	const legacySchema = `
CREATE TABLE sessions (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
CREATE TABLE messages (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), role TEXT NOT NULL, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
CREATE TABLE pins (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
CREATE TABLE file_snapshots (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), path TEXT NOT NULL, file_exists INTEGER NOT NULL CHECK(file_exists IN (0,1)), mode INTEGER NOT NULL, content BLOB NOT NULL, PRIMARY KEY(session_id,turn,path));
INSERT INTO sessions(id,title) VALUES ('legacy','Legacy chat');
INSERT INTO messages(session_id,turn,role,content) VALUES ('legacy',1,'user','old question'),('legacy',1,'assistant','old answer');
`
	if _, err := legacy.Exec(legacySchema); err != nil {
		_ = legacy.Close()
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	msgs, err := store.Messages("legacy")
	if err != nil || len(msgs) != 2 || msgs[0].Content != "old question" || msgs[1].Content != "old answer" {
		t.Fatalf("legacy messages not readable after migration: %+v err=%v", msgs, err)
	}
	if msgs[0].Metadata != "" || msgs[1].Metadata != "" {
		t.Fatalf("legacy messages received unexpected metadata: %+v", msgs)
	}
	if err := store.SaveCompaction(CompactionState{SessionID: "legacy", Summary: "s", ThroughMessageID: 2, MessagesJSON: "[]"}); err != nil {
		t.Fatalf("session_state not created during migration: %v", err)
	}
	if err := store.DeleteSession("legacy"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetSession("legacy"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("legacy session remained after delete: %v", err)
	}
}

func TestOpenRestrictsDatabaseFileMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "apollo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sessions.db")
	if err := os.WriteFile(path, []byte{}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("database file mode = %o, want 0600", info.Mode().Perm())
	}

	newPath := filepath.Join(t.TempDir(), "nested", "fresh.db")
	s2, err := Open(newPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	info, err = os.Stat(newPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("new database file mode = %o, want 0600", info.Mode().Perm())
	}
}
