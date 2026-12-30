// Package config loads Apollo's user configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Config contains provider selection and optional model overrides.
type Config struct {
	Provider      string                     `json:"provider,omitempty"`
	Model         string                     `json:"model,omitempty"`
	CompactModel  string                     `json:"compact_model,omitempty"`
	SubagentModel string                     `json:"subagent_model,omitempty"`
	Providers     map[string]Provider        `json:"providers,omitempty"`
	Models        map[string]ThinkingProfile `json:"models,omitempty"`
	MCPServers    map[string]MCPServer       `json:"mcp_servers,omitempty"`
}

// Provider describes a built-in or custom API endpoint. Type is the adapter
// family (for example, "openai" or "anthropic").
type Provider struct {
	Type    string `json:"type,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	APIKey  string `json:"api_key,omitempty"`
}

// MCPServer describes a configured MCP server.
type MCPServer struct {
	Type       string            `json:"type,omitempty"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Dir        string            `json:"dir,omitempty"`
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
	Disabled   bool              `json:"disabled,omitempty"`
	MaxDescLen int               `json:"max_desc_len,omitempty"`
}

// ThinkingProfile overrides reasoning capabilities for a model ID.
type ThinkingProfile struct {
	ThinkingLevels  []string `json:"thinking_levels,omitempty"`
	ReasoningEffort string   `json:"reasoning_effort,omitempty"`
	BudgetTokens    int      `json:"budget_tokens,omitempty"`
}

// Default returns an empty, usable configuration without embedded credentials.
func Default() Config {
	return Config{Providers: map[string]Provider{}, Models: map[string]ThinkingProfile{}, MCPServers: map[string]MCPServer{}}
}

// Load loads $XDG_CONFIG_HOME/apollo/config.json, or ~/.config/apollo/config.json.
// A missing file is created with mode 0600, without replacing an existing file.
func Load() (Config, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Config{}, fmt.Errorf("find configuration directory: %w", err)
	}
	return LoadFile(filepath.Join(dir, "apollo", "config.json"))
}

// LoadFile loads path, creating a secure default on first use. Environment
// variables in string values use os.ExpandEnv semantics; missing variables
// expand to an empty string. Expansion is in memory only.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return Config{}, fmt.Errorf("create configuration directory: %w", err)
		}
		f, createErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if createErr == nil {
			_, writeErr := f.WriteString("{}\n")
			closeErr := f.Close()
			if writeErr != nil {
				return Config{}, fmt.Errorf("write configuration: %w", writeErr)
			}
			if closeErr != nil {
				return Config{}, fmt.Errorf("close configuration: %w", closeErr)
			}
			return Default(), nil
		}
		if !os.IsExist(createErr) {
			return Config{}, fmt.Errorf("create configuration: %w", createErr)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("read configuration: %w", err)
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("parse configuration: %w", err)
	}
	if _, ok := raw.(map[string]any); !ok {
		return Config{}, fmt.Errorf("parse configuration: expected JSON object")
	}
	data, err = json.Marshal(expand(raw))
	if err != nil {
		return Config{}, fmt.Errorf("expand configuration: %w", err)
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse configuration: %w", err)
	}
	return cfg, nil
}

func expand(value any) any {
	switch v := value.(type) {
	case string:
		return os.ExpandEnv(v)
	case []any:
		for i := range v {
			v[i] = expand(v[i])
		}
	case map[string]any:
		for key, item := range v {
			v[key] = expand(item)
		}
	}
	return value
}
