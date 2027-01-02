package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func typeRunes(m *Model, text string) {
	for _, r := range text {
		sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestEnterSubmitsMessageInsteadOfOpeningModelPicker(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true

	typeRunes(m, "hello world")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.ActivePicker() != PickerNone {
		t.Fatalf("Enter must submit input, not open picker %q", m.ActivePicker())
	}
	if q.Len() != 1 {
		t.Fatalf("expected message queued on Enter, queue len=%d", q.Len())
	}
	if m.InputValue() != "" {
		t.Fatalf("expected input cleared after Enter, got %q", m.InputValue())
	}
}

func TestTypedSlashCommandsExecuteOnEnter(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Typing "/mode" keeps autocomplete active, but Enter must execute the
	// exact command instead of accepting completion or opening the model picker.
	typeRunes(m, "/mode")
	if kind, _, _ := m.AutocompleteState(); kind != AutocompleteCommand {
		t.Fatalf("expected slash autocomplete active, got %q", kind)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode after Enter, got %q", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Typing a partial command + Enter still accepts the completion.
	typeRunes(m, "/mo")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.InputValue() != "/mode " {
		t.Fatalf("expected partial autocomplete acceptance, got %q", m.InputValue())
	}
	typeText(m, "")

	// "/model" opens the model picker and starts on the active model.
	typeRunes(m, "/model")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel after Enter, got %q", m.ActivePicker())
	}
	if m.pickerCursor != 0 || m.pickerItems[0].Model != "openai/gpt-6-luna" {
		t.Fatalf("expected active model selected, cursor=%d items=%+v", m.pickerCursor, m.pickerItems)
	}
}

func TestCtrlPOpensModelPicker(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel from Ctrl+P, got %q", m.ActivePicker())
	}
}

func TestTextareaShowsSinglePromptMarkerForWrappedInput(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 36, Height: 20})
	typeRunes(m, strings.Repeat("long wrapped prompt text ", 8))
	view := m.input.View()
	if count := strings.Count(view, "›"); count != 1 {
		t.Fatalf("expected exactly one prompt marker, got %d:\n%s", count, view)
	}
}

func TestAssistantUsesModelNameAndShowsLoadingSpinner(t *testing.T) {
	now := time.Unix(1700000000, 0)
	m := NewModel(Options{
		ActiveModel:    "openai/gpt-6-luna",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
		Now:            func() time.Time { return now },
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m.agentRunning = true
	m.runStartedAt = now
	m.refreshViewport(true)
	loading := m.View()
	if !strings.Contains(loading, spinnerFrames[0]) ||
		!strings.Contains(loading, "Waiting for openai/gpt-6-luna") ||
		!strings.Contains(loading, "[Esc to cancel]") {
		t.Fatalf("expected loading indicator while waiting for model:\n%s", loading)
	}

	// Spinner ticks advance the animation frame.
	sendMsg(m, spinnerTickMsg{})
	if m.spinnerFrame != 1 {
		t.Fatalf("expected spinner frame 1 after tick, got %d", m.spinnerFrame)
	}
	if !strings.Contains(m.View(), spinnerFrames[1]) {
		t.Fatalf("expected updated spinner frame in view:\n%s", m.View())
	}

	// First streamed text replaces the loading line and labels the response
	// with the actual model name instead of the generic app name.
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "Hello!"}})
	view := m.View()
	if strings.Contains(view, "is thinking...") {
		t.Fatalf("loading indicator should disappear once text streams:\n%s", view)
	}
	if strings.Contains(view, "Apollo:") {
		t.Fatalf("assistant response should use model label, not Apollo:\n%s", view)
	}
	if !strings.Contains(view, "openai/gpt-6-luna:") || !strings.Contains(view, "Hello") {
		t.Fatalf("expected model name and response in view:\n%s", view)
	}
	for _, blk := range m.Blocks() {
		if blk.Kind == BlockAssistant && (blk.Title != "openai/gpt-6-luna" || blk.Content != "Hello!") {
			t.Fatalf("expected assistant block titled with model and streamed content, got %+v", blk)
		}
	}

	m.finishRunningBlocks()
	m.agentRunning = false
}

func TestThinkingBlockCanExpandAndCollapseWhileRunning(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true
	m.runStartedAt = m.now()

	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventThinkingDelta, Delta: "reasoning secret"}})
	view := m.View()
	if !strings.Contains(view, "Thinking...") || strings.Contains(view, "reasoning secret") {
		t.Fatalf("expected collapsed running thinking block:\n%s", view)
	}
	if !strings.Contains(view, "[Alt+O to expand]") {
		t.Fatalf("expected expand hint on thinking block:\n%s", view)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	view = m.View()
	if !strings.Contains(view, "reasoning secret") || !strings.Contains(view, "[Alt+O to collapse]") {
		t.Fatalf("expected expanded thinking content:\n%s", view)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	view = m.View()
	if strings.Contains(view, "reasoning secret") {
		t.Fatalf("expected thinking content collapsed again:\n%s", view)
	}

	m.finishRunningBlocks()
	m.agentRunning = false
}

func TestStatusBarAndPromptLayoutStayCompact(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	view := m.View()
	if got := lipgloss.Height(view); got > 30 {
		t.Fatalf("view overflows 30-row terminal: height=%d", got)
	}
	lines := strings.Split(view, "\n")
	status := lines[len(lines)-1]
	if got := lipgloss.Width(status); got != 100 {
		t.Fatalf("status bar should span terminal width 100, got %d", got)
	}
	if inputH := m.input.Height(); inputH != 3 {
		t.Fatalf("prompt composer must stay compact at 3 rows, got %d", inputH)
	}
	if vpH := m.viewport.Height; vpH < 20 {
		t.Fatalf("chat viewport should absorb the unused terminal rows, height=%d", vpH)
	}
	if got := lipgloss.Width(m.View()); got > 100 {
		t.Fatalf("view overflows 100-column terminal: width=%d", got)
	}

	for i := 0; i < 60; i++ {
		m.appendNotice("conversation line", false)
	}
	m.refreshViewport(true)
	if inputH := m.input.Height(); inputH != 3 {
		t.Fatalf("prompt should stay 3 rows with a full chat log, got %d", inputH)
	}
	if got := lipgloss.Height(m.View()); got > 30 {
		t.Fatalf("view overflows with full chat log: height=%d", got)
	}
}

func TestThinkCommandOpensAutoDetectedPicker(t *testing.T) {
	cfg := config.Default()
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "high"}}
	m := NewModel(Options{
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		ThinkingLevel:  provider.ThinkingNone,
		Config:         cfg,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking {
		t.Fatalf("expected PickerThinking from /think, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 3 {
		t.Fatalf("expected 3 auto-detected thinking levels, got %d: %+v", len(m.pickerItems), m.pickerItems)
	}
	if m.pickerItems[0].Thinking != provider.ThinkingNone ||
		m.pickerItems[1].Thinking != provider.ThinkingLow ||
		m.pickerItems[2].Thinking != provider.ThinkingHigh {
		t.Fatalf("unexpected thinking picker order: %+v", m.pickerItems)
	}
	if m.pickerCursor != 0 {
		t.Fatalf("expected cursor on active level none, got %d", m.pickerCursor)
	}

	// Navigate and select interactively without typing a level argument.
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveThinkingLevel() != provider.ThinkingHigh || m.ActivePicker() != PickerNone {
		t.Fatalf("expected high selected and picker closed, level=%s picker=%s", m.ActiveThinkingLevel(), m.ActivePicker())
	}

	// Re-opening starts on the newly active level.
	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking || m.pickerCursor != 2 {
		t.Fatalf("expected picker cursor on current high, picker=%s cursor=%d", m.ActivePicker(), m.pickerCursor)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Unsupported direct level is rejected instead of silently drifting.
	typeText(m, "/think high")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh {
		t.Fatalf("expected direct supported /think high to stay high, got %s", m.ActiveThinkingLevel())
	}
	typeText(m, "/think max")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh || !strings.Contains(lastNoticeText(m), "not available") {
		t.Fatalf("expected /think max rejected, level=%s notice=%q", m.ActiveThinkingLevel(), lastNoticeText(m))
	}
}

func lastNoticeText(m *Model) string {
	if m == nil || len(m.blocks) == 0 {
		return ""
	}
	return m.blocks[len(m.blocks)-1].Content
}

func TestThinkPickerHonorsConfigLimitedModel(t *testing.T) {
	cfg := config.Default()
	cfg.Models["openai/gpt-6-luna"] = config.ThinkingProfile{ThinkingLevels: []string{"none"}}
	m := NewModel(Options{
		ActiveModel:    "openai/gpt-6-luna",
		ActiveProvider: "tokenrouter",
		Config:         cfg,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking || len(m.pickerItems) != 1 || m.pickerItems[0].Thinking != provider.ThinkingNone {
		t.Fatalf("expected only configured none level, picker=%s items=%+v", m.ActivePicker(), m.pickerItems)
	}
}

func TestRenderMarkdownDoesNotLeakTerminalQueryResponses(t *testing.T) {
	out := RenderMarkdown("# Hello\n\nSome **bold** text.", 60)
	if strings.Contains(out, "]11;") || strings.Contains(out, ";rgb:") {
		t.Fatalf("markdown rendering leaked terminal response bytes: %q", out)
	}
}

func TestModelPickerScrollsAndFitsTerminal(t *testing.T) {
	const total = 45
	models := make([]ModelOption, 0, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("model-%02d", i)
		models = append(models, ModelOption{Provider: "tokenrouter", Model: id, Label: id})
	}
	active := "model-30"
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    active,
		Models:         models,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 20})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel, got %q", m.ActivePicker())
	}
	if m.pickerCursor != 30 {
		t.Fatalf("expected cursor on active model 30, got %d", m.pickerCursor)
	}

	view := m.View()
	if got := lipgloss.Height(view); got > 20 {
		t.Fatalf("picker view overflows terminal: height=%d:\n%s", got, view)
	}
	if !strings.Contains(view, "model-30") || !strings.Contains(view, "31/45") {
		t.Fatalf("selected model not visible in picker:\n%s", view)
	}

	// Scrolling up must move the cursor and keep the selection in view.
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.pickerCursor != 29 {
		t.Fatalf("expected cursor 29 after Up, got %d", m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-29") || strings.Contains(view, "model-30") {
		// model-30 may still be in the window if centered; only require model-29.
		if !strings.Contains(view, "model-29") {
			t.Fatalf("cursor row not visible after Up:\n%s", view)
		}
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyEnd})
	if m.pickerCursor != total-1 {
		t.Fatalf("expected cursor %d after End, got %d", total-1, m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-44") || !strings.Contains(view, "45/45") {
		t.Fatalf("last model not visible after End:\n%s", view)
	}
	if got := lipgloss.Height(view); got > 20 {
		t.Fatalf("picker view overflows after End: height=%d", got)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyHome})
	if m.pickerCursor != 0 {
		t.Fatalf("expected cursor 0 after Home, got %d", m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-00") || !strings.Contains(view, "1/45") {
		t.Fatalf("first model not visible after Home:\n%s", view)
	}
}

func TestModelPickerGroupsProvidersAndSupportsSearch(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["alpha"] = config.Provider{Type: "openai", BaseURL: "https://alpha.example/v1"}
	cfg.Providers["beta"] = config.Provider{Type: "openai", BaseURL: "https://beta.example/v1"}
	m := NewModel(Options{
		Config:         cfg,
		ActiveProvider: "alpha",
		ActiveModel:    "alpha-one",
		Models: []ModelOption{
			{Provider: "beta", Model: "beta-one", Label: "Beta One", ContextWindow: 128_000},
			{Provider: "alpha", Model: "alpha-one", Label: "Alpha One", ContextWindow: 200_000},
			{Provider: "beta", Model: "beta-two", Label: "beta-two"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected model picker, got %q", m.ActivePicker())
	}

	// Models stay grouped under their first-seen provider order while the
	// cursor still tracks the active model across groups.
	wantOrder := []string{"beta-one", "beta-two", "alpha-one"}
	if len(m.pickerItems) != len(wantOrder) {
		t.Fatalf("picker items = %+v", m.pickerItems)
	}
	for i, want := range wantOrder {
		if m.pickerItems[i].Model != want {
			t.Fatalf("item %d = %q, want %q (items=%+v)", i, m.pickerItems[i].Model, want, m.pickerItems)
		}
	}
	if m.pickerCursor != 2 {
		t.Fatalf("expected cursor on active alpha-one (2), got %d", m.pickerCursor)
	}
	view := stripTestANSI(m.View())
	for _, want := range []string{"▾ beta (2)", "▾ alpha (1)", "Alpha One", "200k ctx", "Search:"} {
		if !strings.Contains(view, want) {
			t.Fatalf("grouped picker missing %q:\n%s", want, view)
		}
	}

	// Search matches provider names and shows every model in that group.
	typeRunes(m, "beta")
	if m.pickerQuery != "beta" || len(m.pickerItems) != 2 {
		t.Fatalf("provider search query=%q items=%+v", m.pickerQuery, m.pickerItems)
	}
	if m.pickerItems[0].Model != "beta-one" || m.pickerItems[1].Model != "beta-two" {
		t.Fatalf("provider search items = %+v", m.pickerItems)
	}
	view = stripTestANSI(m.View())
	if !strings.Contains(view, "▾ beta (2)") || strings.Contains(view, "▾ alpha") || strings.Contains(view, "Alpha One") {
		t.Fatalf("provider search leaked non-matching models:\n%s", view)
	}

	// Ctrl+U clears the filter and restores the active model cursor.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.pickerQuery != "" || len(m.pickerItems) != 3 || m.pickerCursor != 2 {
		t.Fatalf("after clear query=%q cursor=%d items=%+v", m.pickerQuery, m.pickerCursor, m.pickerItems)
	}

	// Multi-term search narrows across provider + model, and Enter selects the
	// filtered result from its own provider.
	typeRunes(m, "beta two")
	if len(m.pickerItems) != 1 || m.pickerItems[0].Model != "beta-two" {
		t.Fatalf("multi-term search items=%+v", m.pickerItems)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerNone || m.ActiveModelName() != "beta-two" {
		t.Fatalf("expected beta-two selected and picker closed, model=%q picker=%q", m.ActiveModelName(), m.ActivePicker())
	}

	// Esc clears a non-empty query before closing the picker.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	typeRunes(m, "alpha")
	if len(m.pickerItems) != 1 || m.pickerItems[0].Model != "alpha-one" {
		t.Fatalf("model search items=%+v", m.pickerItems)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.ActivePicker() != PickerModel || m.pickerQuery != "" || len(m.pickerItems) != 3 {
		t.Fatalf("first Esc should clear search: picker=%q query=%q items=%+v", m.ActivePicker(), m.pickerQuery, m.pickerItems)
	}
	if m.pickerCursor != 1 {
		t.Fatalf("expected cursor restored to active beta-two (1), got %d", m.pickerCursor)
	}

	// A query with no matches shows an empty state and Enter is harmless.
	typeRunes(m, "does-not-exist")
	if len(m.pickerItems) != 0 {
		t.Fatalf("expected no matches, got %+v", m.pickerItems)
	}
	view = stripTestANSI(m.View())
	if !strings.Contains(view, "Select Model (0/0)") || !strings.Contains(view, "No models match") {
		t.Fatalf("missing empty search state:\n%s", view)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerModel || m.ActiveModelName() != "beta-two" {
		t.Fatalf("Enter on empty search changed state: picker=%q model=%q", m.ActivePicker(), m.ActiveModelName())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.ActivePicker() != PickerNone {
		t.Fatalf("second Esc should close picker, got %q", m.ActivePicker())
	}
}

func TestModelPickerSearchSurvivesCatalogRefresh(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider: "p",
		ActiveModel:    "alpha",
		Models: []ModelOption{
			{Provider: "p", Model: "alpha", Label: "alpha", ContextWindow: 64_000},
			{Provider: "p", Model: "beta", Label: "beta", ContextWindow: 64_000},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	typeRunes(m, "alpha")
	if len(m.pickerItems) != 1 || m.pickerQuery != "alpha" {
		t.Fatalf("setup query=%q items=%+v", m.pickerQuery, m.pickerItems)
	}

	sendMsg(m, ModelsRefreshedMsg{
		Models: []ModelOption{
			{Provider: "p", Model: "alpha", Label: "alpha", ContextWindow: 128_000},
			{Provider: "p", Model: "alpha-next", Label: "alpha-next", ContextWindow: 128_000},
			{Provider: "p", Model: "gamma", Label: "gamma", ContextWindow: 128_000},
		},
		ContextWindows: map[string]int{"alpha": 128_000, "alpha-next": 128_000, "gamma": 128_000},
	})
	if m.ActivePicker() != PickerModel || m.pickerQuery != "alpha" {
		t.Fatalf("refresh lost search state: picker=%q query=%q", m.ActivePicker(), m.pickerQuery)
	}
	if len(m.pickerItems) != 2 || m.pickerItems[0].Model != "alpha" || m.pickerItems[1].Model != "alpha-next" {
		t.Fatalf("refresh did not preserve search filter: %+v", m.pickerItems)
	}
	if m.pickerCursor != 0 || m.pickerItems[m.pickerCursor].Model != "alpha" {
		t.Fatalf("refresh did not preserve selected model: cursor=%d items=%+v", m.pickerCursor, m.pickerItems)
	}
	view := stripTestANSI(m.View())
	if strings.Contains(view, "gamma") || !strings.Contains(view, "128k ctx") {
		t.Fatalf("refresh view mismatch:\n%s", view)
	}
}
