package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelOverrideMapCompatibility(t *testing.T) {
	var cfg Config
	if err := json.Unmarshal([]byte(`{"compact_model":{"provider":"anthropic","model":"small"},"subagent_model":{"model":"worker"}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.CompactModel != "anthropic/small" || cfg.SubagentModel != "worker" {
		t.Fatalf("models = %q, %q", cfg.CompactModel, cfg.SubagentModel)
	}
}

func TestLoadCreatesSecureDefault(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers == nil || cfg.Models == nil {
		t.Fatal("default maps are nil")
	}
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "apollo", "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}

func TestLoadCustomConfiguration(t *testing.T) {
	t.Setenv("APOLLO_TEST_KEY", "secret")
	t.Setenv("APOLLO_TEST_MODEL", "model-a")
	path := filepath.Join(t.TempDir(), "config.json")
	input := `{"provider":"custom","model":"${APOLLO_TEST_MODEL}","compact_model":"small","subagent_model":"worker","providers":{"custom":{"type":"openai","base_url":"https://example.test/v1","api_key":"$APOLLO_TEST_KEY"}},"models":{"model-a":{"thinking_levels":["low","high"],"reasoning_effort":"high","budget_tokens":1024}}}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "custom" || cfg.Model != "model-a" || cfg.CompactModel != "small" || cfg.SubagentModel != "worker" {
		t.Fatalf("config = %+v", cfg)
	}
	if p := cfg.Providers["custom"]; p.Type != "openai" || p.APIKey != "secret" || p.BaseURL != "https://example.test/v1" {
		t.Fatalf("provider = %+v", p)
	}
	if p := cfg.Models["model-a"]; len(p.ThinkingLevels) != 2 || p.ReasoningEffort != "high" || p.BudgetTokens != 1024 {
		t.Fatalf("profile = %+v", p)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != input || strings.Contains(string(data), "secret") {
		t.Fatal("configuration was modified or secret persisted")
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	for _, input := range []string{`{`, `null`, `[]`, `{"models":{"x":{"budget_tokens":"bad"}}}`} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadFile(path); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestConfigRuntimeLimitsPermissionModeAndModelCapabilities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	input := `{
  "provider": "p",
  "model": "m",
  "permission_mode": "plan",
  "verify_commands": ["go test ./..."],
  "verify_repair_attempts": 2,
  "max_iterations": 12,
  "max_tool_calls": 34,
  "run_timeout_sec": 90,
  "token_budget": 50000,
  "context_window": 64000,
  "max_output_tokens": 2048,
  "mcp_servers": {"srv": {"type": "stdio", "command": "x", "connect_timeout_sec": 3}},
  "models": {"m": {"context_window": 32000, "max_output_tokens": 1024, "api": "responses", "supports_tools": false, "supports_streaming": true}}
}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PermissionMode != "plan" || len(cfg.VerifyCommands) != 1 || cfg.VerifyRepairAttempts != 2 || cfg.MaxIterations != 12 || cfg.MaxToolCalls != 34 || cfg.RunTimeoutSec != 90 || cfg.TokenBudget != 50000 {
		t.Fatalf("runtime config not loaded: %+v", cfg)
	}
	if cfg.MCPServers["srv"].ConnectTimeoutSec != 3 {
		t.Fatalf("mcp connect timeout not loaded: %+v", cfg.MCPServers["srv"])
	}
	if got := cfg.EffectiveContextWindow("m", 128000); got != 32000 {
		t.Fatalf("per-model context window=%d want 32000", got)
	}
	if got := cfg.EffectiveContextWindow("other", 128000); got != 64000 {
		t.Fatalf("global context window=%d want 64000", got)
	}
	if got := cfg.EffectiveMaxOutputTokens("m", 4096); got != 1024 {
		t.Fatalf("per-model max output=%d want 1024", got)
	}
	if got := cfg.EffectiveMaxOutputTokens("other", 4096); got != 2048 {
		t.Fatalf("global max output=%d want 2048", got)
	}
	profile := cfg.Models["m"]
	if profile.API != "responses" || profile.SupportsTools == nil || *profile.SupportsTools || profile.SupportsStreaming == nil || !*profile.SupportsStreaming {
		t.Fatalf("model capability fields not loaded: %+v", profile)
	}
}

func TestInferContextWindowFamilies(t *testing.T) {
	cases := map[string]int{
		"openai/gpt-6-luna":           1_000_000,
		"openai/gpt-5.6-sol":          1_000_000,
		"gpt-4.1":                     1_047_576,
		"gpt-4o":                      128_000,
		"anthropic/claude-sonnet-4":   200_000,
		"claude-sonnet-4[1m]":         1_000_000,
		"deepseek/deepseek-v4.1":      1_000_000,
		"moonshot/kimi-k3":            1_000_000,
		"zai/glm-5.3":                 1_000_000,
		"minimax/minimax-m3.1":        1_000_000,
		"google/gemini-2.5-pro":       1_000_000,
		"tokenrouterai/stabil-openai": 200_000,
		"totally-unknown-model":       0,
	}
	for model, want := range cases {
		if got := InferContextWindow(model); got != want {
			t.Errorf("InferContextWindow(%q) = %d, want %d", model, got, want)
		}
	}
}

func TestEffectiveContextWindowAutoDetectionAndPrecedence(t *testing.T) {
	cfg := Default()
	if got := cfg.EffectiveContextWindow("openai/gpt-6-luna", 0); got != 1_000_000 {
		t.Fatalf("inferred context window = %d, want 1000000", got)
	}
	if got := cfg.EffectiveContextWindow("unknown-model", 0); got != 128000 {
		t.Fatalf("unknown model fallback = %d, want 128000", got)
	}
	if got := cfg.EffectiveContextWindow("unknown-model", 4096); got != 4096 {
		t.Fatalf("explicit fallback = %d, want 4096", got)
	}

	cfg.DetectedContextWindows = map[string]int{"openai/gpt-6-luna": 640000}
	if got := cfg.EffectiveContextWindow("openai/gpt-6-luna", 0); got != 640000 {
		t.Fatalf("detected context window = %d, want 640000", got)
	}
	if got := cfg.EffectiveContextWindow("openai/gpt-6-luna", 2048); got != 2048 {
		t.Fatalf("caller fallback should beat detected metadata, got %d", got)
	}

	cfg.ContextWindow = 32000
	if got := cfg.EffectiveContextWindow("openai/gpt-6-luna", 0); got != 32000 {
		t.Fatalf("global config context window = %d, want 32000", got)
	}
	cfg.Models["openai/gpt-6-luna"] = ThinkingProfile{ContextWindow: 16000}
	if got := cfg.EffectiveContextWindow("openai/gpt-6-luna", 0); got != 16000 {
		t.Fatalf("per-model config context window = %d, want 16000", got)
	}
}

func TestModelThinkingProfileAliasAndDetectedMetadata(t *testing.T) {
	cfg := Default()
	cfg.Models["deepseek/deepseek-v4.1-flash-1214"] = ThinkingProfile{
		ThinkingLevels:  []string{"none", "low", "medium", "high"},
		ReasoningEffort: "medium",
	}
	profile := cfg.ModelThinkingProfile("deepseek-v4-1-flash-1214")
	if got := strings.Join(profile.ThinkingLevels, ","); got != "none,low,medium,high" {
		t.Fatalf("configured alias profile levels = %q", got)
	}
	if profile.ReasoningEffort != "medium" {
		t.Fatalf("configured alias reasoning effort = %q", profile.ReasoningEffort)
	}

	cfg = Default()
	cfg.DetectedThinking = map[string]DetectedThinking{
		"deepseek-v4-1-flash-1214": {
			Reasoning: true,
			Options:   []string{"none", "low", "high", "max"},
		},
	}
	profile = cfg.ModelThinkingProfile("deepseek/deepseek-v4.1-flash-1214")
	if got := strings.Join(profile.ThinkingLevels, ","); got != "none,low,high,max" {
		t.Fatalf("detected metadata profile levels = %q", got)
	}

	// Explicit per-model overrides remain authoritative over catalog metadata.
	cfg.Models["deepseek/deepseek-v4.1-flash-1214"] = ThinkingProfile{ThinkingLevels: []string{"low"}}
	profile = cfg.ModelThinkingProfile("deepseek-v4-1-flash-1214")
	if got := strings.Join(profile.ThinkingLevels, ","); got != "low" {
		t.Fatalf("explicit override should win, got %q", got)
	}

	// Provider metadata explicitly declaring no reasoning disables family fallback.
	cfg = Default()
	cfg.DetectedThinking = map[string]DetectedThinking{
		"deepseek-v4-1-flash-1214": {Reasoning: false},
	}
	profile = cfg.ModelThinkingProfile("deepseek-v4-1-flash-1214")
	if got := strings.Join(profile.ThinkingLevels, ","); got != "none" {
		t.Fatalf("explicit unsupported metadata should yield none, got %q", got)
	}

	// Metadata that affirms reasoning without listing options exposes a safe default.
	cfg.DetectedThinking = map[string]DetectedThinking{
		"vendor/custom-reasoner": {Reasoning: true},
	}
	profile = cfg.ModelThinkingProfile("custom-reasoner")
	if len(profile.ThinkingLevels) != 4 || profile.ThinkingLevels[1] != "low" {
		t.Fatalf("generic detected reasoning levels = %v", profile.ThinkingLevels)
	}
}

func TestEffectiveLimitsResolveAliasKeys(t *testing.T) {
	cfg := Default()
	cfg.Models["deepseek/deepseek-v4.1-flash-1214"] = ThinkingProfile{
		ContextWindow:   777000,
		MaxOutputTokens: 12345,
	}
	if got := cfg.EffectiveContextWindow("deepseek-v4-1-flash-1214", 0); got != 777000 {
		t.Fatalf("alias context window = %d", got)
	}
	if got := cfg.EffectiveMaxOutputTokens("deepseek-v4-1-flash-1214", 0); got != 12345 {
		t.Fatalf("alias max output = %d", got)
	}
	cfg.DetectedContextWindows = map[string]int{"deepseek/deepseek-v4.1-flash-1214": 888000}
	cfg.Models = map[string]ThinkingProfile{}
	if got := cfg.EffectiveContextWindow("deepseek-v4-1-flash-1214", 0); got != 888000 {
		t.Fatalf("detected alias context window = %d", got)
	}
}

func TestLoadFileTightensExistingConfigDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "apollo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"provider":"x"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("existing config dir mode = %o, want 0700", info.Mode().Perm())
	}
}
