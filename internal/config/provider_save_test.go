package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveProviderPreservesRawConfigAndActivates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apollo", "config.json")
	input := `{
  "provider": "existing",
  "model": "existing-model",
  "providers": {
    "existing": {"type": "openai", "base_url": "https://existing.example/v1", "api_key": "$EXISTING_KEY"}
  },
  "models": {"m": {"context_window": 32000}},
  "verify_commands": ["go test ./..."],
  "unknown_field": {"keep": true}
}`
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(input), 0644); err != nil {
		t.Fatal(err)
	}
	if err := SaveProvider(path, "custom", Provider{Type: "anthropic", BaseURL: "https://anthropic.example/v1", APIKey: "$NEW_KEY"}, true, "claude-test"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config mode = %o, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"$EXISTING_KEY"`, `"$NEW_KEY"`, `"unknown_field"`, `"keep": true`, `"verify_commands"`, `"context_window": 32000`, `"provider": "custom"`, `"model": "claude-test"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config missing %q:\n%s", want, text)
		}
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "custom" || cfg.Model != "claude-test" {
		t.Fatalf("active provider/model = %q/%q", cfg.Provider, cfg.Model)
	}
	custom := cfg.Providers["custom"]
	if custom.Type != "anthropic" || custom.BaseURL != "https://anthropic.example/v1" {
		t.Fatalf("saved provider = %+v", custom)
	}
}

func TestSaveProviderWithoutActivatePreservesSelectionAndCreatesSecureFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apollo", "config.json")
	if err := SaveProvider(path, "local", Provider{Type: "openai", BaseURL: "http://localhost:8080/v1"}, false, "ignored-model"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config mode = %o, want 0600", info.Mode().Perm())
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "" || cfg.Model != "" {
		t.Fatalf("activate=false changed selection: %q/%q", cfg.Provider, cfg.Model)
	}
	p := cfg.Providers["local"]
	if p.Type != "openai" || p.BaseURL != "http://localhost:8080/v1" || p.APIKey != "" {
		t.Fatalf("provider = %+v", p)
	}
}

func TestSaveProviderRejectsInvalidInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cases := []struct {
		name     string
		provider Provider
	}{
		{"", Provider{Type: "openai"}},
		{"bad name", Provider{Type: "openai"}},
		{"bad/name", Provider{Type: "openai"}},
		{"name", Provider{Type: "gemini"}},
	}
	for _, tc := range cases {
		if err := SaveProvider(path, tc.name, tc.provider, true, "m"); err == nil {
			t.Fatalf("expected error for name=%q provider=%+v", tc.name, tc.provider)
		}
	}
}

func TestSaveProviderTightensExistingConfigDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "apollo")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := SaveProvider(path, "p", Provider{Type: "openai", BaseURL: "https://example.test"}, true, "m"); err != nil {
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
