package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

func sendKey(m *Model, key tea.KeyMsg) {
	next, _ := m.Update(key)
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
}

func sendMsg(m *Model, msg tea.Msg) {
	next, _ := m.Update(msg)
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
}

func typeText(m *Model, text string) {
	m.input.Focus()
	m.input.SetValue(text)
	m.input.CursorEnd()
}

func TestPromptQueueQueuedBadgeAndUpPopLast(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveModel:    "gpt-4o",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingMedium,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true

	// Submit first message while agent is running -> queued with [Queued] badge.
	m.input.Focus()
	m.input.SetValue("first steer message")
	m.input.CursorEnd()
	if m.InputValue() != "first steer message" {
		t.Fatalf("expected input text before Enter, got %q", m.InputValue())
	}
	if _, cmd := m.submitInput(); cmd != nil {
		_ = cmd()
	}
	if q.Len() != 1 {
		t.Fatalf("expected queue len 1, got %d", q.Len())
	}
	if !strings.Contains(m.View(), "[Queued]") || !strings.Contains(m.View(), "first steer message") {
		t.Fatalf("expected [Queued] badge in view:\n%s", m.View())
	}

	// Submit second message while agent is running.
	typeText(m, "second steer message")
	if _, cmd := m.submitInput(); cmd != nil {
		_ = cmd()
	}
	if q.Len() != 2 {
		t.Fatalf("expected queue len 2, got %d", q.Len())
	}

	// Empty input + Up pops the latest queued item back into editor.
	m.input.Reset()
	m.input.Focus()
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.InputValue() != "second steer message" {
		t.Fatalf("expected popped text in input, got %q", m.InputValue())
	}
	if q.Len() != 1 {
		t.Fatalf("expected queue len 1 after first PopLast, got %d", q.Len())
	}
	view := m.View()
	if strings.Contains(view, "[Queued]  second steer message") {
		t.Fatalf("expected popped message removed from [Queued] queue:\n%s", view)
	}

	// Empty input + Up again pops the remaining queued item.
	m.input.Reset()
	m.input.Focus()
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.InputValue() != "first steer message" {
		t.Fatalf("expected first steer message popped, got %q", m.InputValue())
	}
	if q.Len() != 0 {
		t.Fatalf("expected queue len 0 after second PopLast, got %d", q.Len())
	}
}

func TestCollapsibleThinkingAndToolCtrlO(t *testing.T) {
	m := NewModel(Options{
		ActiveModel:    "claude-sonnet-4",
		PermissionMode: tools.ModePlan,
		ThinkingLevel:  provider.ThinkingHigh,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventThinkingDelta,
		Delta: "Secret internal reasoning trace",
	}})
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:     agent.EventThinkingDone,
		Thinking: &provider.ThinkingBlock{Vendor: provider.VendorAnthropic, Text: "Secret internal reasoning trace"},
	}})

	// Collapsed by default.
	if strings.Contains(m.View(), "Secret internal reasoning trace") {
		t.Fatalf("expected thinking block collapsed by default:\n%s", m.View())
	}

	// Ctrl+O expands latest collapsible block (thinking).
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	if !strings.Contains(m.View(), "Secret internal reasoning trace") {
		t.Fatalf("expected thinking block expanded after Ctrl+O:\n%s", m.View())
	}

	// Add tool block with unified diff, collapsed by default, expanded on Ctrl+O.
	tc := &provider.ToolCall{ID: "t1", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventToolStart, ToolCall: tc}})
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:     agent.EventToolEnd,
		ToolCall: tc,
		Result: &tools.ExecResult{
			Summary: "Edited a.go (+1 -1)",
			Diff:    "--- a/a.go\n+++ b/a.go\n-old\n+new",
		},
	}})

	if strings.Contains(m.View(), "-old") {
		t.Fatalf("expected diff collapsed by default:\n%s", m.View())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	if !strings.Contains(m.View(), "-old") || !strings.Contains(m.View(), "+new") {
		t.Fatalf("expected diff expanded after Ctrl+O:\n%s", m.View())
	}
}

func TestToolPreviewAndCollapseOnNextTurn(t *testing.T) {
	m := NewModel(Options{})
	tc := &provider.ToolCall{ID: "cmd", Name: "bash", Arguments: json.RawMessage(`{"command":"mkdir -p project"}`)}
	m.handleAgentEvent(agent.Event{Type: agent.EventToolStart, ToolCall: tc})
	if got := m.renderBlock(m.blocks[len(m.blocks)-1]); !strings.Contains(got, "mkdir -p project") {
		t.Fatalf("running command missing: %s", got)
	}
	m.handleAgentEvent(agent.Event{Type: agent.EventToolEnd, ToolCall: tc, Result: &tools.ExecResult{Output: "first\nsecond\nthird"}})
	got := m.renderBlock(m.blocks[len(m.blocks)-1])
	if !strings.Contains(got, "first") || !strings.Contains(got, "second") || strings.Contains(got, "third") {
		t.Fatalf("unexpected preview: %s", got)
	}
	m.toggleLatestCollapsible()
	if !m.blocks[len(m.blocks)-1].Expanded {
		t.Fatal("expected expanded tool")
	}
	m.appendUserBlock("next turn")
	if m.blocks[len(m.blocks)-2].Expanded {
		t.Fatal("previous tool remained expanded")
	}

	write := &provider.ToolCall{ID: "write", Name: "write_file", Arguments: json.RawMessage(`{"path":"project/index.html"}`)}
	m.handleAgentEvent(agent.Event{Type: agent.EventToolStart, ToolCall: write})
	if got := m.renderBlock(m.blocks[len(m.blocks)-1]); !strings.Contains(got, "project/index.html") {
		t.Fatalf("running file path missing: %s", got)
	}
}

func TestShortcutsStatusBarAutocompleteEscAndDoubleCtrlC(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "tui"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "tui", "model.go"), []byte("package tui"), 0644); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1700000000, 0)
	m := NewModel(Options{
		ProjectRoot:      root,
		ActiveModel:      "gpt-5",
		PermissionMode:   tools.ModePlan,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 1000,
		UsedContext:      250,
		Models: []ModelOption{
			{Provider: "openai", Model: "gpt-5", Label: "GPT-5"},
			{Provider: "anthropic", Model: "claude-sonnet-4", Label: "Claude Sonnet 4"},
		},
		Now: func() time.Time { return now },
	})
	m.SetProjectFiles(CollectProjectFiles(root, 50))
	sendMsg(m, tea.WindowSizeMsg{Width: 110, Height: 30})

	// Status bar check: [Model | Mode | Think | Context%]
	view := m.View()
	if !strings.Contains(view, "gpt-5") ||
		!strings.Contains(view, "Mode: Plan") ||
		!strings.Contains(view, "Think: none") ||
		!strings.Contains(view, "25%") {
		t.Fatalf("unexpected status bar output:\n%s", view)
	}

	// Shift+Tab cycles Plan -> Normal -> YOLO.
	sendKey(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.Mode() != tools.ModeNormal {
		t.Fatalf("expected ModeNormal after Shift+Tab, got %s", m.Mode())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.Mode() != tools.ModeYOLO {
		t.Fatalf("expected ModeYOLO after second Shift+Tab, got %s", m.Mode())
	}

	// Alt+T cycles thinking level.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	if m.ActiveThinkingLevel() != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLow after Alt+T, got %s", m.ActiveThinkingLevel())
	}

	// Ctrl+P opens model picker and Enter selects second model.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel open, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "claude-sonnet-4" || m.ActivePicker() != PickerNone {
		t.Fatalf("expected claude-sonnet-4 selected, model=%s picker=%s", m.ActiveModelName(), m.ActivePicker())
	}

	// @file autocomplete + Tab acceptance.
	typeText(m, "inspect @model.go")
	m.updateAutocomplete()
	kind, cands, _ := m.AutocompleteState()
	if kind != AutocompleteFile || len(cands) == 0 {
		t.Fatalf("expected @file autocomplete candidates, kind=%s len=%d", kind, len(cands))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	if !strings.Contains(m.InputValue(), "@internal/tui/model.go") {
		t.Fatalf("expected @file completion applied, got %q", m.InputValue())
	}

	// /command autocomplete.
	typeText(m, "/mo")
	m.updateAutocomplete()
	ckind, ccands, _ := m.AutocompleteState()
	if ckind != AutocompleteCommand || len(ccands) == 0 {
		t.Fatalf("expected /command autocomplete candidates, kind=%s len=%d", ckind, len(ccands))
	}

	// Clear autocomplete state before testing Esc cancellation of active run.
	typeText(m, "")
	m.clearAutocomplete()

	var canceled atomic.Bool
	_, cancel := context.WithCancel(context.Background())
	m.agentRunning = true
	m.cancelRun = func() {
		canceled.Store(true)
		cancel()
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !canceled.Load() {
		t.Fatal("expected Esc to cancel active run")
	}

	// First Ctrl+C does not quit; double Ctrl+C within window quits.
	_, cmd1 := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd1 != nil {
		t.Fatal("first Ctrl+C should not immediately quit")
	}
	now = now.Add(500 * time.Millisecond)
	nextM, cmd2 := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd2 == nil {
		t.Fatal("expected tea.Quit command on second Ctrl+C within window")
	}
	if typed, ok := nextM.(*Model); ok && !typed.quitting {
		t.Fatal("expected model quitting flag set")
	}
	var _ sync.Mutex
}
