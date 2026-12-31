package tui

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

func newSessionTestStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newSessionTestModel(t *testing.T, store *db.Store, currentID, currentTitle string) (*Model, *captureProvider, *agent.Agent) {
	t.Helper()
	fp := &captureProvider{}
	ag := agent.New(agent.Config{
		Provider:         fp,
		Queue:            agent.NewPromptQueue(),
		Store:            store,
		SessionID:        currentID,
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
	m := NewModel(Options{
		Agent:            ag,
		Queue:            agent.NewPromptQueue(),
		Store:            store,
		Config:           config.Default(),
		SessionID:        currentID,
		SessionTitle:     currentTitle,
		ActiveProvider:   "capture",
		ActiveModel:      "fake-1",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 8000,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 110, Height: 32})
	return m, fp, ag
}

func pickerIndex(items []PickerItem, id string) int {
	for i, item := range items {
		if item.ID == id {
			return i
		}
	}
	return -1
}

func selectSessionPickerItem(t *testing.T, m *Model, id string) {
	t.Helper()
	if m.ActivePicker() != PickerSessions {
		t.Fatalf("expected sessions picker, got %s", m.ActivePicker())
	}
	idx := pickerIndex(m.pickerItems, id)
	if idx < 0 {
		t.Fatalf("session %q not in picker: %+v", id, m.pickerItems)
	}
	for m.pickerCursor < idx {
		sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	for m.pickerCursor > idx {
		sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	}
}

func blockContents(m *Model) string {
	var b strings.Builder
	for _, blk := range m.blocks {
		b.WriteString(blk.Content)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestSessionSwitchRestoresVisibleAndAgentHistory(t *testing.T) {
	store := newSessionTestStore(t)
	if err := store.CreateSession("s1", "First chat"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession("s2", "Second chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("s1", 1, "user", "alpha question"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("s1", 1, "assistant", "alpha answer"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("s2", 1, "user", "beta question"); err != nil {
		t.Fatal(err)
	}

	m, fp, ag := newSessionTestModel(t, store, "s2", "Second chat")
	if err := m.LoadSession("s2"); err != nil {
		t.Fatal(err)
	}
	typeText(m, "/sessions")
	m.submitInput()
	selectSessionPickerItem(t, m, "s1")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.sessionID != "s1" || m.sessionTitle != "First chat" {
		t.Fatalf("switch did not update metadata: id=%q title=%q", m.sessionID, m.sessionTitle)
	}
	if ag.SessionID() != "s1" {
		t.Fatalf("agent still bound to old session: %q", ag.SessionID())
	}
	contents := blockContents(m)
	if !strings.Contains(contents, "alpha question") || !strings.Contains(contents, "alpha answer") {
		t.Fatalf("switched session UI lost history: %q", contents)
	}
	if strings.Contains(contents, "beta question") {
		t.Fatalf("old session transcript leaked into switched session: %q", contents)
	}

	// Next run must send the restored conversation to the provider, not just
	// render it in the UI.
	msgs := make(chan tea.Msg, 200)
	m.eventSender = func(msg tea.Msg) { msgs <- msg }
	typeText(m, "follow up")
	m.submitInput()
	waitForRunDone(t, m, msgs)
	req := fp.lastRequest()
	var seen []string
	for _, msg := range req.Messages {
		seen = append(seen, string(msg.Role)+":"+msg.Content)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "user:alpha question") || !strings.Contains(joined, "assistant:alpha answer") || !strings.Contains(joined, "user:follow up") {
		t.Fatalf("provider request after switch lacked restored history:\n%s", joined)
	}
}

func TestSessionDeleteSelectedActiveAllAndCancel(t *testing.T) {
	store := newSessionTestStore(t)
	if err := store.CreateSession("s1", "One"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession("s2", "Two"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("s1", 1, "user", "delete me"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("s2", 1, "user", "keep me"); err != nil {
		t.Fatal(err)
	}
	m, _, ag := newSessionTestModel(t, store, "s2", "Two")
	if err := m.LoadSession("s2"); err != nil {
		t.Fatal(err)
	}

	// Delete selected non-active session: cancel first.
	typeText(m, "/sessions")
	m.submitInput()
	selectSessionPickerItem(t, m, "s1")
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if m.ActivePicker() != PickerSessionDelete {
		t.Fatalf("expected delete confirmation, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.ActivePicker() != PickerNone {
		t.Fatalf("cancel should close picker, got %s", m.ActivePicker())
	}
	if _, err := store.GetSession("s1"); err != nil {
		t.Fatalf("canceled delete removed s1: %v", err)
	}

	// Confirm delete of selected session; remaining picker reopens.
	typeText(m, "/sessions")
	m.submitInput()
	selectSessionPickerItem(t, m, "s1")
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if _, err := store.GetSession("s1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("s1 not deleted: %v", err)
	}
	if msgs, err := store.Messages("s1"); err != nil || len(msgs) != 0 {
		t.Fatalf("s1 messages not cleaned: %+v %v", msgs, err)
	}
	if m.sessionID != "s2" || ag.SessionID() != "s2" {
		t.Fatalf("non-active delete changed active session: model=%q agent=%q", m.sessionID, ag.SessionID())
	}
	if !strings.Contains(blockContents(m), "keep me") {
		t.Fatalf("non-active delete cleared current transcript: %q", blockContents(m))
	}
	if m.ActivePicker() != PickerSessions {
		t.Fatalf("expected refreshed sessions picker, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Deleting the active session starts a clean replacement session.
	typeText(m, "/sessions")
	m.submitInput()
	selectSessionPickerItem(t, m, "s2")
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if _, err := store.GetSession("s2"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("active s2 not deleted: %v", err)
	}
	if m.sessionID == "s2" || m.sessionID == "" {
		t.Fatalf("active delete did not start a fresh session: %q", m.sessionID)
	}
	if ag.SessionID() != m.sessionID {
		t.Fatalf("agent not rebound after active delete: agent=%q model=%q", ag.SessionID(), m.sessionID)
	}
	if cur, err := store.GetSession(m.sessionID); err != nil || cur.Title != "New session" {
		t.Fatalf("fresh session missing or wrong: %+v err=%v", cur, err)
	}
	if strings.Contains(blockContents(m), "keep me") {
		t.Fatalf("active delete did not clear conversation blocks: %q", blockContents(m))
	}

	// Delete all requires confirmation, cancels safely, then removes everything.
	if err := store.CreateSession("extra", "Extra"); err != nil {
		t.Fatal(err)
	}
	typeText(m, "/sessions")
	m.submitInput()
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if m.ActivePicker() != PickerSessionDeleteAll {
		t.Fatalf("expected delete-all confirmation, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if sessions, err := store.ListSessions(); err != nil || len(sessions) != 2 {
		t.Fatalf("canceled delete-all changed sessions: %+v %v", sessions, err)
	}
	typeText(m, "/sessions")
	m.submitInput()
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	sessions, err := store.ListSessions()
	if err != nil || len(sessions) != 1 || sessions[0].ID != m.sessionID {
		t.Fatalf("delete-all did not leave exactly one fresh session: %+v err=%v current=%q", sessions, err, m.sessionID)
	}
	if ag.SessionID() != m.sessionID {
		t.Fatalf("agent not rebound after delete-all: agent=%q model=%q", ag.SessionID(), m.sessionID)
	}
	if !strings.Contains(blockContents(m), "Deleted all 2 sessions") {
		t.Fatalf("delete-all notice missing: %q", blockContents(m))
	}
}

func TestSessionSlashDeleteCommandsAndRunningGuard(t *testing.T) {
	store := newSessionTestStore(t)
	for _, id := range []string{"s1", "s2", "s3"} {
		if err := store.CreateSession(id, "Chat "+id); err != nil {
			t.Fatal(err)
		}
	}
	m, _, _ := newSessionTestModel(t, store, "s3", "Chat s3")
	if err := m.LoadSession("s3"); err != nil {
		t.Fatal(err)
	}

	out, err := handleSlashCommand(context.Background(), "/sessions delete s1", m)
	if err != nil || out.IsError || !strings.Contains(out.Notice, "Deleted session s1") {
		t.Fatalf("delete command failed: out=%+v err=%v", out, err)
	}
	if _, err := store.GetSession("s1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("s1 still present: %v", err)
	}

	out, err = handleSlashCommand(context.Background(), "/sessions delete missing", m)
	if err != nil || !out.IsError || !strings.Contains(out.Notice, "Failed to delete session") {
		t.Fatalf("missing delete should error: out=%+v err=%v", out, err)
	}
	out, err = handleSlashCommand(context.Background(), "/sessions delete", m)
	if err != nil || !out.IsError || !strings.Contains(out.Notice, "Usage: /sessions delete <session-id>") {
		t.Fatalf("missing id should show usage: out=%+v err=%v", out, err)
	}

	// Deleting the active session via command also rebinds a fresh session.
	out, err = handleSlashCommand(context.Background(), "/sessions delete s3", m)
	if err != nil || out.IsError || !strings.Contains(out.Notice, "Deleted active session s3") {
		t.Fatalf("active delete command failed: out=%+v err=%v", out, err)
	}
	if m.sessionID == "s3" || m.sessionID == "" {
		t.Fatalf("active delete command did not replace session: %q", m.sessionID)
	}

	// Running agents must block deletions rather than deleting live sessions.
	m.agentRunning = true
	if _, err := m.deleteSavedSession("s2"); err == nil || !strings.Contains(err.Error(), "cannot delete sessions while the agent is running") {
		t.Fatalf("expected running guard, got %v", err)
	}
	if _, err := m.deleteAllSavedSessions(); err == nil || !strings.Contains(err.Error(), "cannot delete sessions while the agent is running") {
		t.Fatalf("expected running guard for delete-all, got %v", err)
	}
	m.agentRunning = false
	if _, err := store.GetSession("s2"); err != nil {
		t.Fatalf("guarded delete modified s2: %v", err)
	}

	out, err = handleSlashCommand(context.Background(), "/sessions delete-all", m)
	if err != nil || out.IsError || !strings.Contains(out.Notice, "Deleted all 2 sessions") {
		t.Fatalf("delete-all command failed: out=%+v err=%v", out, err)
	}
	sessions, err := store.ListSessions()
	if err != nil || len(sessions) != 1 || sessions[0].ID != m.sessionID {
		t.Fatalf("delete-all command sessions=%+v err=%v current=%q", sessions, err, m.sessionID)
	}
}

func TestSessionTitleDerivedFromFirstPrompt(t *testing.T) {
	store := newSessionTestStore(t)
	if err := store.CreateSession("s0", "New session"); err != nil {
		t.Fatal(err)
	}
	m, _, ag := newSessionTestModel(t, store, "s0", "New session")
	msgs := make(chan tea.Msg, 200)
	m.eventSender = func(msg tea.Msg) { msgs <- msg }
	typeText(m, "  Fix   the   login bug  \nwith more detail")
	m.submitInput()
	waitForRunDone(t, m, msgs)

	sess, err := store.GetSession("s0")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "Fix the login bug" || m.sessionTitle != "Fix the login bug" {
		t.Fatalf("title not derived from first prompt: db=%q model=%q", sess.Title, m.sessionTitle)
	}
	if ag.SessionID() != "s0" {
		t.Fatalf("unexpected session binding: %q", ag.SessionID())
	}
	if !strings.Contains(m.View(), "Fix the login bug") {
		t.Fatalf("updated title not visible in header:\n%s", m.View())
	}
}
