package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SaveProvider updates path (on disk, without expanding environment references
// in unrelated entries) with a provider entry and optionally marks it active
// with the supplied model. Unrelated configuration fields are preserved and the
// file is replaced atomically with mode 0600.
func SaveProvider(path, name string, provider Provider, activate bool, model string) error {
	name = strings.TrimSpace(name)
	provider.Type = strings.ToLower(strings.TrimSpace(provider.Type))
	provider.BaseURL = strings.TrimSpace(provider.BaseURL)
	provider.APIKey = strings.TrimSpace(provider.APIKey)
	model = strings.TrimSpace(model)
	if name == "" {
		return fmt.Errorf("provider name must not be empty")
	}
	if provider.Type != "openai" && provider.Type != "anthropic" {
		return fmt.Errorf("provider type must be openai or anthropic")
	}
	if strings.ContainsAny(name, " \t\r\n/") {
		return fmt.Errorf("provider name must not contain whitespace or '/'")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("config path must not be empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	raw := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil {
		if len(strings.TrimSpace(string(data))) > 0 {
			if err := json.Unmarshal(data, &raw); err != nil {
				return fmt.Errorf("parse configuration: %w", err)
			}
			if raw == nil {
				raw = map[string]any{}
			}
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read configuration: %w", err)
	}

	providers := map[string]any{}
	if existing, ok := raw["providers"]; ok && existing != nil {
		parsed, ok := existing.(map[string]any)
		if !ok {
			return fmt.Errorf("configuration providers must be a JSON object")
		}
		providers = parsed
	}
	entry := map[string]any{
		"type":     provider.Type,
		"base_url": provider.BaseURL,
	}
	if provider.APIKey != "" {
		entry["api_key"] = provider.APIKey
	}
	providers[name] = entry
	raw["providers"] = providers
	if activate {
		raw["provider"] = name
		if model != "" {
			raw["model"] = model
		}
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("encode configuration: %w", err)
	}
	out = append(out, '\n')
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary configuration: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("secure temporary configuration: %w", err)
	}
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary configuration: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary configuration: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace configuration: %w", err)
	}
	cleanup = false
	return nil
}
