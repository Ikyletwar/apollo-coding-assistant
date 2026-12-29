package db

import (
	"database/sql"
	"errors"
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
