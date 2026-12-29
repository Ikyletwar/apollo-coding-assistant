package tui

import (
	"context"
	"fmt"
	"os"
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

func lastNoticeText(m *Model) string {
	blocks := m.Blocks()
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == BlockInfo || blocks[i].Kind == BlockError {
			return blocks[i].Content
		}
	}
	return ""
}

func TestSlashNewCreatesSQLiteSessionAndResetsAgent(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("old-sess", "Old session"); err != nil {
		t.Fatal(err)
	}
	fp := &captureProvider{}
	ag := agent.New(agent.Config{
		Provider:         fp,
		Queue:            agent.NewPromptQueue(),
		Store:            store,
		SessionID:        "old-sess",
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
	if _, err := ag.Run(context.Background(), "old prompt", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPin("old-sess", "old pin"); err != nil {
		t.Fatal(err)
	}
	ag.SetPins([]string{"old pin"})

	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		SessionID:      "old-sess",
		SessionTitle:   "Old session",
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		InitialPins:    []string{"old pin"},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/new")
	m.submitInput()

	if m.sessionID == "" || m.sessionID == "old-sess" {
		t.Fatalf("expected new session id, got %q", m.sessionID)
	}
	if m.sessionTitle != "New session" {
		t.Fatalf("expected New session title, got %q", m.sessionTitle)
	}
	if len(ag.Messages()) != 0 {
		t.Fatalf("expected agent history reset, got %d messages", len(ag.Messages()))
	}
	if len(ag.Pins()) != 0 || len(m.pins) != 0 {
		t.Fatalf("expected pins cleared, agent=%v model=%v", ag.Pins(), m.pins)
	}
	if m.usedContext != 0 {
		t.Fatalf("expected context usage reset, got %d", m.usedContext)
	}
	if !strings.Contains(lastNoticeText(m), "Started new session") {
		t.Fatalf("expected new session notice, got %q", lastNoticeText(m))
	}
	sess, err := store.GetSession(m.sessionID)
	if err != nil {
		t.Fatalf("new session not persisted in SQLite: %v", err)
	}
	if sess.Title != "New session" {
		t.Fatalf("unexpected persisted title %q", sess.Title)
	}

	// A subsequent turn persists under the new session only.
	msgsCh := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgsCh <- msg })
	m.SetRunContext(context.Background())
	typeText(m, "fresh prompt")
	m.submitInput()
	waitForRunDone(t, m, msgsCh)
	newMsgs, err := store.Messages(m.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	var sawFresh bool
	for _, msg := range newMsgs {
		if msg.Role == "user" && msg.Content == "fresh prompt" {
			sawFresh = true
		}
	}
	if !sawFresh {
		t.Fatalf("expected fresh prompt persisted under new session, got %+v", newMsgs)
	}
	oldMsgs, err := store.Messages("old-sess")
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range oldMsgs {
		if strings.Contains(msg.Content, "fresh prompt") {
			t.Fatalf("new session message leaked into old session: %+v", oldMsgs)
		}
	}
}

func TestSlashSessionsReloadsHistoryAndPinsFromSQLite(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("sess-alpha", "Alpha"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession("sess-beta", "Beta"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 1, "user", "hello alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 1, "assistant", "hi alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 2, "user", "second turn"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPin("sess-alpha", "alpha invariant"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-beta", 1, "user", "beta prompt"); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	ag.NewSession("sess-beta")
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		SessionID:      "sess-beta",
		SessionTitle:   "Beta",
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// /sessions opens a picker populated from SQLite.
	typeText(m, "/sessions")
	m.submitInput()
	if m.ActivePicker() != PickerSessions {
		t.Fatalf("expected PickerSessions, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 2 {
		t.Fatalf("expected 2 session picker items, got %d", len(m.pickerItems))
	}

	// Select sess-alpha regardless of list order.
	foundIdx := -1
	for i, it := range m.pickerItems {
		if it.ID == "sess-alpha" {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		t.Fatalf("sess-alpha missing from picker items: %+v", m.pickerItems)
	}
	for m.pickerCursor < foundIdx {
		sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected picker closed after selection, got %s", m.ActivePicker())
	}
	if m.sessionID != "sess-alpha" || m.sessionTitle != "Alpha" {
		t.Fatalf("session metadata not reloaded: id=%q title=%q", m.sessionID, m.sessionTitle)
	}
	hist := ag.Messages()
	if len(hist) != 3 {
		t.Fatalf("expected 3 history messages loaded into agent, got %d: %+v", len(hist), hist)
	}
	if hist[0].Role != provider.RoleUser || hist[0].Content != "hello alpha" ||
		hist[1].Role != provider.RoleAssistant || hist[1].Content != "hi alpha" {
		t.Fatalf("unexpected reloaded history: %+v", hist)
	}
	if ag.SessionID() != "sess-alpha" {
		t.Fatalf("expected agent bound to sess-alpha, got %q", ag.SessionID())
	}
	if len(ag.Pins()) != 1 || ag.Pins()[0] != "alpha invariant" {
		t.Fatalf("expected pins loaded into agent, got %v", ag.Pins())
	}
	if len(m.pins) != 1 || m.pins[0] != "alpha invariant" {
		t.Fatalf("expected pins loaded into TUI, got %v", m.pins)
	}
	var sawUserBlock, sawAssistantBlock bool
	for _, b := range m.blocks {
		if b.Kind == BlockUser && b.Content == "hello alpha" {
			sawUserBlock = true
		}
		if b.Kind == BlockAssistant && b.Content == "hi alpha" {
			sawAssistantBlock = true
		}
	}
	if !sawUserBlock || !sawAssistantBlock {
		t.Fatalf("expected reloaded chat blocks, got %+v", m.blocks)
	}

	// Direct /sessions <id> also reloads.
	typeText(m, "/sessions sess-beta")
	m.submitInput()
	if m.sessionID != "sess-beta" || ag.SessionID() != "sess-beta" {
		t.Fatalf("direct /sessions failed: model=%q agent=%q", m.sessionID, ag.SessionID())
	}
	if len(ag.Messages()) != 1 || ag.Messages()[0].Content != "beta prompt" {
		t.Fatalf("unexpected direct reload history: %+v", ag.Messages())
	}
	if len(ag.Pins()) != 0 || len(m.pins) != 0 {
		t.Fatalf("expected pins cleared for beta, agent=%v model=%v", ag.Pins(), m.pins)
	}
}

func TestSlashPinUndoUsageAndExport(t *testing.T) {
	root := t.TempDir()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("s1", "Session One"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("modified a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("created new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("created b"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 1, Path: "a.txt", Exists: true, Mode: 0644, Content: []byte("original a")}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 1, Path: "new.txt", Exists: false, Mode: 0644, Content: []byte{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 2, Path: "b.txt", Exists: false, Mode: 0644, Content: []byte{}}); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	ag.NewSession("s1")
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		ProjectRoot:    root,
		SessionID:      "s1",
		ActiveModel:    "model-a",
		ActiveProvider: "capture",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// /pin lifecycle with SQLite persistence and agent sync.
	typeText(m, "/pin keep CGO_ENABLED=0")
	m.submitInput()
	if len(m.pins) != 1 || m.pins[0] != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not added in model: %v", m.pins)
	}
	if len(ag.Pins()) != 1 || ag.Pins()[0] != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not synced to agent: %v", ag.Pins())
	}
	dbPins, err := store.Pins("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dbPins) != 1 || dbPins[0].Content != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not persisted: %+v", dbPins)
	}
	typeText(m, "/pin list")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "keep CGO_ENABLED=0") {
		t.Fatalf("pin list missing note: %q", lastNoticeText(m))
	}
	typeText(m, "/pin clear")
	m.submitInput()
	if len(m.pins) != 0 || len(ag.Pins()) != 0 {
		t.Fatalf("pins not cleared: model=%v agent=%v", m.pins, ag.Pins())
	}
	dbPins, err = store.Pins("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dbPins) != 0 {
		t.Fatalf("pins not cleared from SQLite: %+v", dbPins)
	}

	// /undo list, /undo <turn>, and default latest /undo.
	typeText(m, "/undo list")
	m.submitInput()
	listNotice := lastNoticeText(m)
	if !strings.Contains(listNotice, "turn 1") || !strings.Contains(listNotice, "turn 2") || !strings.Contains(listNotice, "a.txt") {
		t.Fatalf("unexpected /undo list output: %q", listNotice)
	}

	typeText(m, "/undo 1")
	m.submitInput()
	aData, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(aData) != "original a" {
		t.Fatalf("turn 1 rollback failed: %q", aData)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected new.txt removed by undo, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("turn 2 file should remain after undoing turn 1: %v", err)
	}
	remaining, err := store.Snapshots("s1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected turn 1 snapshots deleted, got %d", len(remaining))
	}

	typeText(m, "/undo")
	m.submitInput()
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected b.txt removed by latest undo, err=%v", err)
	}
	typeText(m, "/undo")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "Nothing to undo") {
		t.Fatalf("expected Nothing to undo, got %q", lastNoticeText(m))
	}

	// /usage aggregates totals and per-model breakdown from agent events.
	m.activeModel = "model-a"
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventUsage,
		Usage: &provider.Usage{InputTokens: 10, OutputTokens: 5, ReasoningTokens: 2, CacheReadTokens: 1, CacheWriteTokens: 1},
	}})
	m.activeModel = "model-b"
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventUsage,
		Usage: &provider.Usage{InputTokens: 20, OutputTokens: 7, ReasoningTokens: 0, CacheReadTokens: 3, CacheWriteTokens: 0},
	}})
	typeText(m, "/usage")
	m.submitInput()
	usageNotice := lastNoticeText(m)
	for _, want := range []string{"Input: 30", "Output: 12", "Reasoning: 2", "Cache read: 4", "cache_read", "Total: 49", "model-a", "model-b"} {
		if !strings.Contains(usageNotice, want) {
			t.Fatalf("/usage output missing %q:\n%s", want, usageNotice)
		}
	}

	// /export writes the transcript relative to the project root.
	m.appendUserBlock("export me")
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "exported answer"}})
	typeText(m, "/export out/transcript.md")
	m.submitInput()
	exported, err := os.ReadFile(filepath.Join(root, "out", "transcript.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(exported)
	for _, want := range []string{"# Apollo Session Transcript", "export me", "exported answer"} {
		if !strings.Contains(text, want) {
			t.Fatalf("exported transcript missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(lastNoticeText(m), "Exported session transcript") {
		t.Fatalf("unexpected export notice: %q", lastNoticeText(m))
	}
}

func TestSlashCompactInitSkillsSetupHelp(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	globalDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(globalDir, "skills", "alpha"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "skills", "alpha", "SKILL.md"),
		[]byte("---\nname: alpha\ndescription: Alpha skill\n---\n\nALPHA BODY\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".apollo", "skills", "beta"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".apollo", "skills", "beta", "SKILL.md"),
		[]byte("---\nname: beta\ndescription: Beta skill\n---\n\nBETA BODY\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	for i := 1; i <= 3; i++ {
		if _, err := ag.Run(context.Background(), fmt.Sprintf("turn %d", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Providers["custom"] = config.Provider{Type: "openai", BaseURL: "http://localhost:1234/v1", APIKey: "super-secret-value"}
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "high"}}

	m := NewModel(Options{
		Agent:           ag,
		Queue:           agent.NewPromptQueue(),
		Config:          cfg,
		ProjectRoot:     root,
		GlobalConfigDir: globalDir,
		ActiveModel:     "fake-1",
		ActiveProvider:  "custom",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	typeText(m, "/compact")
	m.submitInput()
	compactNotice := lastNoticeText(m)
	if !strings.Contains(compactNotice, "Context compacted") || !strings.Contains(compactNotice, "Tujuan & Scope User") {
		t.Fatalf("unexpected /compact notice:\n%s", compactNotice)
	}
	if len(ag.Messages()) == 0 {
		t.Fatal("expected compacted agent history to remain non-empty")
	}

	typeText(m, "/init")
	m.submitInput()
	initNotice := lastNoticeText(m)
	if !strings.Contains(initNotice, "Generated AGENT.md") {
		t.Fatalf("unexpected /init notice: %q", initNotice)
	}
	agentMD, err := os.ReadFile(filepath.Join(root, "AGENT.md"))
	if err != nil {
		t.Fatalf("AGENT.md not generated: %v", err)
	}
	if !strings.Contains(string(agentMD), "Hello from fake provider.") {
		t.Fatalf("AGENT.md missing generated content: %q", agentMD)
	}

	typeText(m, "/skills")
	m.submitInput()
	skillsNotice := lastNoticeText(m)
	for _, want := range []string{"alpha", "Alpha skill", "beta", "Beta skill"} {
		if !strings.Contains(skillsNotice, want) {
			t.Fatalf("/skills output missing %q:\n%s", want, skillsNotice)
		}
	}
	typeText(m, "/skills beta")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "BETA BODY") {
		t.Fatalf("/skills <name> did not load body: %q", lastNoticeText(m))
	}

	typeText(m, "/setup")
	m.submitInput()
	setupNotice := lastNoticeText(m)
	for _, want := range []string{"Config file:", "custom", "http://localhost:1234/v1", "API key set", "fake-1"} {
		if !strings.Contains(setupNotice, want) {
			t.Fatalf("/setup output missing %q:\n%s", want, setupNotice)
		}
	}
	if strings.Contains(setupNotice, "super-secret-value") {
		t.Fatalf("/setup leaked API key:\n%s", setupNotice)
	}

	typeText(m, "/help")
	m.submitInput()
	helpNotice := lastNoticeText(m)
	for _, want := range []string{"/undo", "/pin", "/sessions", "/export", "Ctrl+O", "Shift+Tab", "Ctrl+P"} {
		if !strings.Contains(helpNotice, want) {
			t.Fatalf("/help output missing %q:\n%s", want, helpNotice)
		}
	}
}

func TestSlashModeModelThinkHandlers(t *testing.T) {
	fp := &captureProvider{}
	ag := newTestAgent(fp)
	cfg := config.Default()
	cfg.Models["model-b"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "medium", "high", "xhigh", "max"}}
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		ActiveModel:    "model-a",
		ActiveProvider: "capture",
		PermissionMode: tools.ModeNormal,
		Config:         cfg,
		Models: []ModelOption{
			{Provider: "capture", Model: "model-a", Label: "Model A"},
			{Provider: "capture", Model: "model-b", Label: "Model B"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/mode")
	m.submitInput()
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/mode plan")
	m.submitInput()
	if m.Mode() != tools.ModePlan {
		t.Fatalf("expected Plan mode, got %s", m.Mode())
	}

	typeText(m, "/model")
	m.submitInput()
	if m.ActivePicker() != PickerModel || len(m.pickerItems) != 2 {
		t.Fatalf("expected PickerModel with 2 items, picker=%s items=%d", m.ActivePicker(), len(m.pickerItems))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/model model-b")
	m.submitInput()
	if m.ActiveModelName() != "model-b" {
		t.Fatalf("expected model-b after /model model-b, got %s", m.ActiveModelName())
	}

	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking {
		t.Fatalf("expected PickerThinking from /think, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 6 {
		t.Fatalf("expected 6 auto-detected thinking levels, got %d", len(m.pickerItems))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/think high")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh {
		t.Fatalf("expected high thinking, got %s", m.ActiveThinkingLevel())
	}

	typeText(m, "/does-not-exist")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "Unknown slash command") {
		t.Fatalf("expected unknown command notice, got %q", lastNoticeText(m))
	}
}
