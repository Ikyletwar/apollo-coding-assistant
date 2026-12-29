package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
