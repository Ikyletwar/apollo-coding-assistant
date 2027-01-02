package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	tea "github.com/charmbracelet/bubbletea"
)

func runThink(t *testing.T, m *Model, arg string) SlashActionOutcome {
	t.Helper()
	out, err := handleSlashCommand(context.Background(), "/think "+arg, m)
	if err != nil {
		t.Fatalf("/think %s returned error: %v", arg, err)
	}
	return out
}

func availableLabels(m *Model) string {
	levels := m.availableThinkingLevels()
	labels := make([]string, 0, len(levels))
	for _, level := range levels {
		labels = append(labels, FormatThinkLabel(level))
	}
	return strings.Join(labels, ",")
}

func TestThinkUsesProviderPrefixedConfiguredProfileAlias(t *testing.T) {
	cfg := config.Default()
	cfg.Models["deepseek/deepseek-v4.1-flash-1214"] = config.ThinkingProfile{
		ThinkingLevels:  []string{"none", "low", "medium", "high"},
		ReasoningEffort: "medium",
	}
	m := NewModel(Options{
		ActiveProvider: "KENARIID",
		ActiveModel:    "deepseek-v4-1-flash-1214",
		Config:         cfg,
		ThinkingLevel:  provider.ThinkingLow,
	})
	if got := availableLabels(m); got != "none,low,medium,high" {
		t.Fatalf("available levels = %q", got)
	}
	if out := runThink(t, m, "low"); out.IsError || out.NewThinking != provider.ThinkingLow {
		t.Fatalf("/think low failed: %+v", out)
	}
	if out := runThink(t, m, "max"); !out.IsError || !strings.Contains(out.Notice, "available: none, low, medium, high") {
		t.Fatalf("/think max should reject with full availability, got %+v", out)
	}
}

func TestThinkUsesCatalogReasoningMetadata(t *testing.T) {
	cfg := config.Default()
	cfg.DetectedThinking = map[string]config.DetectedThinking{
		"deepseek-v4-1-flash-1214": {Reasoning: true, Options: []string{"none", "low", "high", "max"}},
		"claude-fable-5":           {Reasoning: true, Options: []string{"low", "medium", "high", "xhigh", "max"}},
	}
	m := NewModel(Options{
		ActiveProvider: "KENARIID",
		ActiveModel:    "deepseek-v4-1-flash-1214",
		Config:         cfg,
		ThinkingLevel:  provider.ThinkingNone,
	})
	if got := availableLabels(m); got != "none,low,high,max" {
		t.Fatalf("deepseek available levels = %q", got)
	}
	if out := runThink(t, m, "high"); out.IsError || out.NewThinking != provider.ThinkingHigh {
		t.Fatalf("/think high failed: %+v", out)
	}
	if out := runThink(t, m, "medium"); !out.IsError || !strings.Contains(out.Notice, "available: none, low, high, max") {
		t.Fatalf("/think medium should reject unsupported catalog level, got %+v", out)
	}

	picker, err := handleSlashCommand(context.Background(), "/think", m)
	if err != nil || picker.OpenPicker != PickerThinking || len(picker.PickerItems) != 4 {
		t.Fatalf("picker = %+v err=%v", picker, err)
	}

	if err := m.selectModel("KENARIID", "claude-fable-5"); err != nil {
		t.Fatalf("selectModel failed: %v", err)
	}
	if got := availableLabels(m); got != "low,medium,high,xhigh,max" {
		t.Fatalf("claude available levels = %q", got)
	}
	if out := runThink(t, m, "xhigh"); out.IsError || out.NewThinking != provider.ThinkingXHigh {
		t.Fatalf("/think xhigh failed: %+v", out)
	}
	if out := runThink(t, m, "none"); !out.IsError {
		t.Fatalf("/think none should be unavailable for claude catalog, got %+v", out)
	}
}

func TestThinkFallbacksForTokenRouterAndSerambi(t *testing.T) {
	cfg := config.Default()
	m := NewModel(Options{ActiveProvider: "tokenrouter", ActiveModel: "openai/gpt-6-luna", Config: cfg})
	if out := runThink(t, m, "high"); out.IsError || out.NewThinking != provider.ThinkingHigh {
		t.Fatalf("gpt-6 fallback /think high failed: %+v", out)
	}
	if out := runThink(t, m, "xhigh"); out.IsError || out.NewThinking != provider.ThinkingXHigh {
		t.Fatalf("gpt-6 fallback /think xhigh failed: %+v", out)
	}

	m.activeModel = "anthropic/claude-opus-5.6"
	if out := runThink(t, m, "max"); out.IsError || out.NewThinking != provider.ThinkingMax {
		t.Fatalf("claude fallback /think max failed: %+v", out)
	}

	m.activeModel = "deepseek/deepseek-v4.1-flash-1214"
	if out := runThink(t, m, "low"); out.IsError || out.NewThinking != provider.ThinkingLow {
		t.Fatalf("deepseek fallback /think low failed: %+v", out)
	}
	if out := runThink(t, m, "max"); out.IsError || out.NewThinking != provider.ThinkingMax {
		t.Fatalf("deepseek fallback /think max failed: %+v", out)
	}

	m.activeProvider = "SerambiRouter"
	m.activeModel = "serambi-router-v1"
	out := runThink(t, m, "low")
	if !out.IsError || !strings.Contains(out.Notice, "available: none") {
		t.Fatalf("unsupported provider should expose none only, got %+v", out)
	}
}

func TestModelsRefreshAppliesDetectedThinkingAndReconcilesLevel(t *testing.T) {
	cfg := config.Default()
	ag := agent.New(agent.Config{ActiveModel: "custom-router", AppConfig: cfg})
	m := NewModel(Options{
		Agent:          ag,
		Config:         cfg,
		ActiveProvider: "SerambiRouter",
		ActiveModel:    "custom-router",
		ThinkingLevel:  provider.ThinkingNone,
	})
	if out := runThink(t, m, "low"); !out.IsError {
		t.Fatalf("expected unsupported level before metadata, got %+v", out)
	}
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	sendMsg(m, ModelsRefreshedMsg{
		Models: []ModelOption{{
			Provider:      "SerambiRouter",
			Model:         "custom-router",
			Label:         "custom-router",
			ContextWindow: 128000,
			Thinking:      &config.DetectedThinking{Reasoning: true, Options: []string{"none", "low", "high", "max"}},
		}},
	})
	if got := availableLabels(m); got != "none,low,high,max" {
		t.Fatalf("refreshed levels = %q", got)
	}
	if out := runThink(t, m, "low"); out.IsError || out.NewThinking != provider.ThinkingLow {
		t.Fatalf("refreshed /think low failed: %+v", out)
	}

	// A later catalog explicitly marking reasoning unsupported overrides family
	// fallback and reconciles an active unsupported thinking level.
	m.activeModel = "deepseek-v4-1-flash-1214"
	if out := runThink(t, m, "low"); out.IsError {
		t.Fatalf("fallback expected low before explicit metadata: %+v", out)
	}
	m.setThinkingLevel(provider.ThinkingLow)
	sendMsg(m, ModelsRefreshedMsg{
		Models: []ModelOption{{
			Provider:      "SerambiRouter",
			Model:         "deepseek-v4-1-flash-1214",
			Label:         "deepseek-v4-1-flash-1214",
			ContextWindow: 1000000,
			Thinking:      &config.DetectedThinking{Reasoning: false},
		}},
	})
	if got := availableLabels(m); got != "none" {
		t.Fatalf("explicit unsupported levels = %q", got)
	}
	if m.ActiveThinkingLevel() != provider.ThinkingNone {
		t.Fatalf("thinking level was not reconciled, got %q", m.ActiveThinkingLevel())
	}
	if out := runThink(t, m, "low"); !out.IsError {
		t.Fatalf("expected explicit unsupported metadata to reject low, got %+v", out)
	}
}
