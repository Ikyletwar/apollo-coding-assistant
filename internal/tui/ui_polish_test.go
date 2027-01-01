package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func stripTestANSI(s string) string {
	return ansiEscapeRE.ReplaceAllString(s, "")
}

func TestFormatTokenCount(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{-5, "0"},
		{0, "0"},
		{999, "999"},
		{1000, "1k"},
		{1500, "1.5k"},
		{12450, "12.4k"},
		{128000, "128k"},
		{1000000, "1m"},
		{1500000, "1.5m"},
	}
	for _, tc := range cases {
		if got := FormatTokenCount(tc.in); got != tc.want {
			t.Errorf("FormatTokenCount(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatContextUsage(t *testing.T) {
	if got := FormatContextUsage(12450, 128000); got != "12.4k/128k (9%)" {
		t.Fatalf("unexpected context usage %q", got)
	}
	if got := FormatContextPercent(200, 100); got != "100%" {
		t.Fatalf("expected clamped percent, got %q", got)
	}
	if got := FormatContextPercent(10, 0); got != "0%" {
		t.Fatalf("expected 0%% without limit, got %q", got)
	}
	if got := FormatContextUsage(-20, 128000); got != "0/128k (0%)" {
		t.Fatalf("expected negative usage clamped to zero, got %q", got)
	}
}

func TestFormatUsageBreakdown(t *testing.T) {
	u := usageTotals{InputTokens: 12450, OutputTokens: 2100, ReasoningTokens: 320}
	if got := FormatUsageBreakdown(u); got != "Tokens 14.9k (↑12.4k ↓2.1k)" {
		t.Fatalf("unexpected usage breakdown %q", got)
	}
	if got := FormatUsageBreakdown(usageTotals{}); got != "Tokens 0" {
		t.Fatalf("unexpected empty usage breakdown %q", got)
	}
}

func TestStatusBarLabelsContextAndSessionTokens(t *testing.T) {
	s := DefaultStyles()
	u := usageTotals{InputTokens: 12450, OutputTokens: 2100, ReasoningTokens: 320}
	out := s.RenderStatusBarWithUsage(
		"openai/gpt-6-luna",
		tools.ModeNormal,
		provider.ThinkingNone,
		12450,
		128000,
		u,
		160,
	)
	for _, want := range []string{
		"openai/gpt-6-luna",
		"Mode: Normal",
		"Think: none",
		"Context",
		"12.4k/128k (9%)",
		"Tokens",
		"14.9k",
		"↑12.4k",
		"↓2.1k",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status bar missing %q:\n%s", want, out)
		}
	}
	if w := lipgloss.Width(out); w != 160 {
		t.Fatalf("expected full-width status bar, got width %d", w)
	}

	// Classic signature keeps a labeled context indicator rather than a bare
	// unlabeled 0%.
	legacy := s.RenderStatusBar("openai/gpt-6-luna", tools.ModeNormal, provider.ThinkingNone, 0, 128000, 160)
	if !strings.Contains(legacy, "Context") || !strings.Contains(legacy, "(0%)") {
		t.Fatalf("legacy status bar must label context usage:\n%s", legacy)
	}
}

func TestStatusBarResponsiveWidthsAndModelPreservation(t *testing.T) {
	s := DefaultStyles()
	u := usageTotals{InputTokens: 12450, OutputTokens: 2100, ReasoningTokens: 320}
	for _, width := range []int{24, 32, 40, 48, 60, 80, 100, 120, 140, 200} {
		out := s.RenderStatusBarWithUsage(
			"openai/gpt-6-luna",
			tools.ModeNormal,
			provider.ThinkingHigh,
			12450,
			128000,
			u,
			width,
		)
		if w := lipgloss.Width(out); w > width {
			t.Errorf("width %d overflowed to %d:\n%s", width, w, out)
		}
		if !strings.Contains(out, "9%") {
			t.Errorf("width %d lost context percentage:\n%s", width, out)
		}
		if width >= 40 && !strings.Contains(out, "gpt-6-luna") {
			t.Errorf("width %d should preserve the model name:\n%s", width, out)
		}
		if width < 40 && !strings.Contains(out, "gpt") {
			t.Errorf("width %d should keep a model name fragment:\n%s", width, out)
		}
	}
}

func TestStatusBarContextWarningAndDangerColors(t *testing.T) {
	s := DefaultStyles()
	renderAt := func(used int) string {
		return s.RenderStatusBarWithUsage("model", tools.ModeNormal, provider.ThinkingNone, used, 100, usageTotals{}, 120)
	}
	normal := renderAt(10)
	warn := renderAt(70)
	danger := renderAt(90)
	if normal == warn || warn == danger {
		t.Fatal("expected distinct context usage styles at warning and danger thresholds")
	}
	if !strings.Contains(normal, "Context 10/100 (10%)") {
		t.Fatalf("unexpected normal context render:\n%s", normal)
	}
}

func TestHelpAndUsageExplainContextVersusTokens(t *testing.T) {
	m := NewModel(Options{
		ActiveModel:      "openai/gpt-6-luna",
		UsedContext:      12450,
		MaxContextTokens: 128000,
	})
	m.recordModelUsage("openai/gpt-6-luna", provider.Usage{
		InputTokens:     12450,
		OutputTokens:    2100,
		ReasoningTokens: 320,
	})

	help := m.formatHelp()
	for _, want := range []string{
		"Context",
		"current context-window occupancy",
		"Tokens",
		"cumulative session tokens",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("/help missing %q:\n%s", want, help)
		}
	}

	usage := m.formatUsageReport()
	for _, want := range []string{
		"Compact total: 14.9k tokens",
		"Context: 12450/128000 (9%)",
		"Context compact: 12.4k/128k (9%)",
		"current context window occupancy (not cumulative token usage)",
		"Input: 12450",
		"Output: 2100",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("/usage missing %q:\n%s", want, usage)
		}
	}
}

func TestViewModelShowsHeaderUsageAndConversationBlocks(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider:   "openai",
		ActiveModel:      "openai/gpt-6-luna",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 128000,
		UsedContext:      12450,
		SessionID:        "sess-20261231-003144-ee4469-1",
		SessionTitle:     "Fix the login bug",
	})
	m.recordModelUsage("openai/gpt-6-luna", provider.Usage{InputTokens: 12450, OutputTokens: 2100, ReasoningTokens: 320})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m.blocks = []ChatBlock{
		{Kind: BlockUser, Content: "Fix the login bug"},
		{Kind: BlockAssistant, Content: "I found the bug", Title: "openai/gpt-6-luna"},
		{Kind: BlockThinking, Content: "checking auth flow", Elapsed: 0},
		{Kind: BlockTool, Title: "read_file", Summary: "Read auth.go (42 lines)"},
	}
	m.refreshViewport(true)

	view := stripTestANSI(m.View())
	for _, want := range []string{
		"Apollo",
		"Fix the login bug",
		"sess-20261231-003144-ee4469-1",
		"Ready",
		"You",
		"openai/gpt-6-luna",
		"I found the bug",
		"Thinking",
		"Read auth.go (42 lines)",
		"Context 12.4k/128k (9%)",
		"Tokens 14.9k",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	if w := lipgloss.Width(m.View()); w > 120 {
		t.Errorf("view overflowed width 120: %d", w)
	}
	if h := lipgloss.Height(m.View()); h > 30 {
		t.Errorf("view overflowed height 30: %d", h)
	}

	// Working state is reflected in the header; empty state offers hints.
	m.blocks = nil
	m.agentRunning = true
	m.refreshViewport(true)
	busy := stripTestANSI(m.View())
	if !strings.Contains(busy, "Working") {
		t.Errorf("expected Working status in header:\n%s", busy)
	}
	m.agentRunning = false
	m.refreshViewport(true)
	empty := stripTestANSI(m.View())
	for _, want := range []string{"Apollo", "What are we building today?", "@ files", "/ commands"} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty state missing %q:\n%s", want, empty)
		}
	}
}

func pickerTestModel(width, height int) *Model {
	m := NewModel(Options{
		ActiveModel:      "openai/gpt-6-luna",
		PermissionMode:   tools.ModeNormal,
		MaxContextTokens: 128000,
		UsedContext:      12450,
		SessionTitle:     "Fix the login bug",
		SessionID:        "sess-20261231-003144-ee4469-1",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func assertViewFits(t *testing.T, view string, width, height int) {
	t.Helper()
	if w := lipgloss.Width(view); w > width {
		t.Errorf("view width overflow: got %d want <= %d\n%s", w, width, view)
	}
	if h := lipgloss.Height(view); h > height {
		t.Errorf("view height overflow: got %d want <= %d\n%s", h, height, view)
	}
}

func TestPickerModalFitsTerminalHeightAndWidth(t *testing.T) {
	for _, height := range []int{8, 10, 12, 13, 16, 24, 30} {
		for _, width := range []int{40, 80} {
			m := pickerTestModel(width, height)
			m.openPicker(PickerSessions, nil, false)
			for i := 0; i < 24; i++ {
				m.pickerItems = append(m.pickerItems, PickerItem{
					ID:     fmt.Sprintf("session-%02d", i),
					Label:  fmt.Sprintf("session-%02d", i),
					Detail: "A long session title that should be truncated cleanly",
				})
			}
			m.pickerCursor = 12
			view := m.View()
			assertViewFits(t, view, width, height)
			if !strings.Contains(view, "Saved Sessions") {
				t.Errorf("%dx%d picker missing heading:\n%s", width, height, view)
			}
			if height >= 13 && !strings.Contains(view, "↑↓ move") {
				t.Errorf("%dx%d picker missing footer hint:\n%s", width, height, view)
			}
			if width >= 80 && height >= 13 && !strings.Contains(view, "d delete") {
				t.Errorf("%dx%d picker missing delete hint:\n%s", width, height, view)
			}
		}
	}
}

func TestSessionDeleteModalUsesDangerStylingAndFits(t *testing.T) {
	m := pickerTestModel(80, 24)
	m.openSessionDeleteConfirm(PickerItem{
		ID:     "sess-1",
		Label:  "sess-1",
		Detail: "Delete this session",
	})
	view := m.View()
	assertViewFits(t, view, 80, 24)
	for _, want := range []string{"Delete Saved Session?", "[y] Delete session", "[n] Keep session", "y / Enter delete"} {
		if !strings.Contains(view, want) {
			t.Errorf("delete modal missing %q:\n%s", want, view)
		}
	}
}

func TestApprovalPreviewIsBoundedAndFitsTerminal(t *testing.T) {
	for _, height := range []int{12, 16, 24, 30} {
		m := pickerTestModel(80, height)
		ch := make(chan bool, 1)
		m.approvalQueue = []ApprovalPrompt{{
			Request: tools.ApprovalRequest{
				ToolName: "write_file",
				Summary:  "Approve write?",
				Preview:  strings.Repeat("preview line that is long enough to wrap maybe\n", 120),
				Diff:     "--- a/file.go\n+++ b/file.go\n-old\n+new\n",
			},
			ReplyCh: ch,
		}}
		m.presentNextApproval()
		view := m.View()
		assertViewFits(t, view, 80, height)
		for _, want := range []string{"Permission Required", "Approve write?", "preview truncated"} {
			if !strings.Contains(view, want) {
				t.Errorf("approval modal height %d missing %q:\n%s", height, want, view)
			}
		}
	}
}

func TestContextWindowAutoDetectionInViewAndModelSwitch(t *testing.T) {
	cfg := config.Default()
	ag := agent.New(agent.Config{
		ActiveModel:      "openai/gpt-6-luna",
		MaxContextTokens: 0,
		AppConfig:        cfg,
	})
	m := NewModel(Options{
		Agent:          ag,
		Config:         cfg,
		ActiveProvider: "test",
		ActiveModel:    "openai/gpt-6-luna",
		UsedContext:    25000,
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
		SessionTitle:   "Auto context",
	})
	if m.maxContext != 1_000_000 {
		t.Fatalf("initial auto context = %d, want 1000000", m.maxContext)
	}
	sendMsg(m, tea.WindowSizeMsg{Width: 160, Height: 24})
	view := stripTestANSI(m.View())
	if !strings.Contains(view, "Context 25k/1m (2%)") {
		t.Fatalf("view missing auto-detected context window:\n%s", view)
	}

	if err := m.selectModel("", "claude-sonnet-4"); err != nil {
		t.Fatal(err)
	}
	if m.maxContext != 200_000 {
		t.Fatalf("switched model context = %d, want 200000", m.maxContext)
	}
	view = stripTestANSI(m.View())
	if !strings.Contains(view, "Context 25k/200k (12%)") {
		t.Fatalf("view missing context after model switch:\n%s", view)
	}

	cfg2 := config.Default()
	cfg2.DetectedContextWindows = map[string]int{"some/model": 64000}
	m2 := NewModel(Options{
		Config:           cfg2,
		ActiveModel:      "some/model",
		MaxContextTokens: 0,
		UsedContext:      6400,
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
	})
	if m2.maxContext != 64000 {
		t.Fatalf("detected metadata context = %d, want 64000", m2.maxContext)
	}
}

func TestModelCatalogRefreshUpdatesOptionsContextAndPicker(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["tokenrouter"] = config.Provider{Type: "openai"}
	cfg.Models["stale/model"] = config.ThinkingProfile{}
	ag := agent.New(agent.Config{ActiveModel: "some/model", AppConfig: cfg})
	refreshCalls := 0
	m := NewModel(Options{
		Agent:          ag,
		Config:         cfg,
		ActiveProvider: "tokenrouter",
		ActiveModel:    "some/model",
		Models:         []ModelOption{{Provider: "tokenrouter", Model: "some/model", Label: "some/model"}},
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
		RefreshModels: func(_ context.Context, _ config.Config, activeProvider, activeModel string) ([]ModelOption, map[string]int, error) {
			if activeProvider != "tokenrouter" || activeModel == "" {
				t.Errorf("refresh called with provider=%q model=%q", activeProvider, activeModel)
			}
			refreshCalls++
			return []ModelOption{
					{Provider: "tokenrouter", Model: "anthropic/claude-opus-5.6", Label: "anthropic/claude-opus-5.6", ContextWindow: 1_000_000},
					{Provider: "tokenrouter", Model: "some/model", Label: "some/model", ContextWindow: 640_000},
				}, map[string]int{
					"anthropic/claude-opus-5.6": 1_000_000,
					"some/model":                640_000,
				}, nil
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 30})

	cmd := m.refreshModelsCmd(false)
	if cmd == nil {
		t.Fatal("expected refresh command")
	}
	msg := cmd()
	refreshed, ok := msg.(ModelsRefreshedMsg)
	if !ok {
		t.Fatalf("expected ModelsRefreshedMsg, got %T", msg)
	}
	sendMsg(m, refreshed)
	if refreshCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", refreshCalls)
	}
	if m.maxContext != 640_000 {
		t.Fatalf("max context after refresh = %d, want 640000", m.maxContext)
	}
	if ag.EffectiveMaxContextTokens("some/model") != 640_000 {
		t.Fatalf("agent context not updated: %d", ag.EffectiveMaxContextTokens("some/model"))
	}
	if len(m.opts.Models) != 2 {
		t.Fatalf("model options not updated: %+v", m.opts.Models)
	}
	if notice := lastNoticeText(m); !strings.Contains(notice, "anthropic/claude-opus-5.6") {
		t.Fatalf("expected new-model notice, got %q", notice)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected model picker, got %q", m.ActivePicker())
	}
	if m.pickerCursor != 1 || m.pickerItems[m.pickerCursor].Model != "some/model" {
		t.Fatalf("picker cursor=%d items=%+v", m.pickerCursor, m.pickerItems)
	}
	view := stripTestANSI(m.View())
	if !strings.Contains(view, "anthropic/claude-opus-5.6") || !strings.Contains(view, "1m ctx") {
		t.Fatalf("picker missing detected model/context detail:\n%s", view)
	}

	// A refresh while the picker is open keeps the cursor on the same model
	// even when new models appear.
	refreshed.Manual = true
	refreshed.Models = append(refreshed.Models, ModelOption{
		Provider: "tokenrouter", Model: "anthropic/claude-sonnet-5.6", Label: "anthropic/claude-sonnet-5.6", ContextWindow: 1_000_000,
	})
	refreshed.ContextWindows["anthropic/claude-sonnet-5.6"] = 1_000_000
	sendMsg(m, refreshed)
	if m.ActivePicker() != PickerModel || m.pickerCursor != 1 || m.pickerItems[m.pickerCursor].Model != "some/model" {
		t.Fatalf("picker selection not preserved: cursor=%d items=%+v", m.pickerCursor, m.pickerItems)
	}
	foundSonnet := false
	for _, item := range m.pickerItems {
		if item.Model == "anthropic/claude-sonnet-5.6" {
			foundSonnet = true
		}
	}
	if !foundSonnet {
		t.Fatalf("new model not added to open picker: %+v", m.pickerItems)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// /model refresh is wired through the slash command outcome and launches
	// an asynchronous manual refresh.
	out, err := handleSlashCommand(context.Background(), "/model refresh", m)
	if err != nil || !out.RefreshModels {
		t.Fatalf("/model refresh outcome=%+v err=%v", out, err)
	}
	m.input.SetValue("/model refresh")
	_, slashCmd := m.submitInput()
	if slashCmd == nil {
		t.Fatal("expected /model refresh to return a refresh command")
	}
	msg = slashCmd()
	manual, ok := msg.(ModelsRefreshedMsg)
	if !ok || !manual.Manual {
		t.Fatalf("expected manual ModelsRefreshedMsg, got %#v", msg)
	}
	sendMsg(m, manual)
	if notice := lastNoticeText(m); !strings.Contains(notice, "Models refreshed") {
		t.Fatalf("expected manual refresh notice, got %q", notice)
	}
}

func TestModelRefreshRemovesMissingModelsAndSwitchesActive(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["p"] = config.Provider{Type: "openai"}
	ag := agent.New(agent.Config{ActiveModel: "gone", AppConfig: cfg})
	m := NewModel(Options{
		Agent:          ag,
		Config:         cfg,
		ActiveProvider: "p",
		ActiveModel:    "gone",
		Models: []ModelOption{
			{Provider: "p", Model: "alive", Label: "alive"},
			{Provider: "p", Model: "gone", Label: "gone"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 30})

	// Live catalog drops "gone" and adds "fresh".
	sendMsg(m, ModelsRefreshedMsg{
		Models: []ModelOption{
			{Provider: "p", Model: "alive", Label: "alive", ContextWindow: 64_000},
			{Provider: "p", Model: "fresh", Label: "fresh", ContextWindow: 128_000},
		},
		ContextWindows: map[string]int{"alive": 64_000, "fresh": 128_000},
	})
	if len(m.opts.Models) != 2 {
		t.Fatalf("models = %+v, want alive+fresh only", m.opts.Models)
	}
	for _, opt := range m.opts.Models {
		if opt.Model == "gone" {
			t.Fatalf("removed model still present: %+v", m.opts.Models)
		}
	}
	if m.activeModel != "alive" || ag.ActiveModel() != "alive" {
		t.Fatalf("active model not switched away from removed one: m=%q agent=%q", m.activeModel, ag.ActiveModel())
	}
	if !strings.Contains(lastNoticeText(m), "no longer available") {
		t.Fatalf("missing switch notice: %q", lastNoticeText(m))
	}

	// Subsequent live catalog drops "fresh" and "alive" in favor of "next".
	sendMsg(m, ModelsRefreshedMsg{
		Models:         []ModelOption{{Provider: "p", Model: "next", Label: "next", ContextWindow: 200_000}},
		ContextWindows: map[string]int{"next": 200_000},
	})
	if len(m.opts.Models) != 1 || m.opts.Models[0].Model != "next" {
		t.Fatalf("models = %+v, want only next", m.opts.Models)
	}
	if m.activeModel != "next" {
		t.Fatalf("active model = %q, want next", m.activeModel)
	}
}
