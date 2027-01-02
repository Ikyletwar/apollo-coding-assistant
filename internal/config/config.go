// Package config loads Apollo's user configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

	// DetectedContextWindows carries model limits discovered from a live
	// provider /models endpoint at startup. It is runtime-only and never
	// persisted to config.json.
	DetectedContextWindows map[string]int `json:"-"`

	// DetectedThinking carries reasoning capability metadata discovered from a
	// live provider /models endpoint. It is runtime-only and never persisted to
	// config.json.
	DetectedThinking map[string]DetectedThinking `json:"-"`

	// Optional runtime limits and safety configuration. Zero values select
	// Apollo's built-in safe defaults.
	MaxIterations        int      `json:"max_iterations,omitempty"`
	MaxToolCalls         int      `json:"max_tool_calls,omitempty"`
	MaxParallelToolCalls int      `json:"max_parallel_tool_calls,omitempty"`
	MaxOutputTokens      int      `json:"max_output_tokens,omitempty"`
	ContextWindow        int      `json:"context_window,omitempty"`
	RunTimeoutSec        int      `json:"run_timeout_sec,omitempty"`
	TokenBudget          int      `json:"token_budget,omitempty"`
	PermissionMode       string   `json:"permission_mode,omitempty"`
	VerifyCommands       []string `json:"verify_commands,omitempty"`
	VerifyRepairAttempts int      `json:"verify_repair_attempts,omitempty"`
}

// UnmarshalJSON accepts legacy model strings and explicit provider/model maps.
func (c *Config) UnmarshalJSON(data []byte) error {
	type plain Config
	var raw struct {
		*plain
		Compact  json.RawMessage `json:"compact_model"`
		Subagent json.RawMessage `json:"subagent_model"`
	}
	raw.plain = (*plain)(c)
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, field := range []struct {
		name   string
		data   json.RawMessage
		target *string
	}{
		{"compact_model", raw.Compact, &c.CompactModel},
		{"subagent_model", raw.Subagent, &c.SubagentModel},
	} {
		if len(field.data) == 0 {
			continue
		}
		var value string
		if err := json.Unmarshal(field.data, &value); err == nil {
			*field.target = value
			continue
		}
		var ref struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		}
		if err := json.Unmarshal(field.data, &ref); err != nil {
			return fmt.Errorf("%s: %w", field.name, err)
		}
		ref.Provider, ref.Model = strings.TrimSpace(ref.Provider), strings.TrimSpace(ref.Model)
		if ref.Model == "" {
			return fmt.Errorf("%s: model is required", field.name)
		}
		value = ref.Model
		if ref.Provider != "" {
			value = ref.Provider + "/" + value
		}
		*field.target = value
	}
	return nil
}

// Provider describes a built-in or custom API endpoint. Type is the adapter
// family (for example, "openai" or "anthropic").
type Provider struct {
	ConnectTimeoutSec int    `json:"connect_timeout_sec,omitempty"`
	HeaderTimeoutSec  int    `json:"header_timeout_sec,omitempty"`
	IdleTimeoutSec    int    `json:"idle_timeout_sec,omitempty"`
	RequestTimeoutSec int    `json:"request_timeout_sec,omitempty"`
	Type              string `json:"type,omitempty"`
	BaseURL           string `json:"base_url,omitempty"`
	APIKey            string `json:"api_key,omitempty"`
}

// MCPServer describes a configured MCP server.
type MCPServer struct {
	Type              string            `json:"type,omitempty"`
	Command           string            `json:"command,omitempty"`
	Args              []string          `json:"args,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	PassEnv           []string          `json:"pass_env,omitempty"`
	Dir               string            `json:"dir,omitempty"`
	URL               string            `json:"url,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	TimeoutSec        int               `json:"timeout_sec,omitempty"`
	ConnectTimeoutSec int               `json:"connect_timeout_sec,omitempty"`
	Disabled          bool              `json:"disabled,omitempty"`
	MaxDescLen        int               `json:"max_desc_len,omitempty"`
	MaxTools          int               `json:"max_tools,omitempty"`
	MaxSchemaBytes    int               `json:"max_schema_bytes,omitempty"`
	Trusted           bool              `json:"trusted,omitempty"`
	AllowedTools      []string          `json:"allowed_tools,omitempty"`
}

// DetectedThinking captures reasoning metadata reported by a provider
// /models endpoint. Presence of an entry in Config.DetectedThinking indicates
// the provider explicitly described reasoning support; the zero value then
// means reasoning is explicitly unsupported.
type DetectedThinking struct {
	Reasoning bool     `json:"reasoning,omitempty"`
	Options   []string `json:"options,omitempty"`
	Toggle    bool     `json:"reasoning_toggle,omitempty"`
}

// ThinkingProfile overrides reasoning capabilities and model limits for a
// model ID. Optional API/capability fields let operator configuration select
// endpoints (for example an OpenAI /responses or /chat/completions endpoint)
// without embedding provider-specific assumptions in agent logic.
type ThinkingProfile struct {
	ThinkingLevels    []string `json:"thinking_levels,omitempty"`
	ReasoningEffort   string   `json:"reasoning_effort,omitempty"`
	BudgetTokens      int      `json:"budget_tokens,omitempty"`
	ContextWindow     int      `json:"context_window,omitempty"`
	MaxOutputTokens   int      `json:"max_output_tokens,omitempty"`
	API               string   `json:"api,omitempty"`
	MaxTokensField    string   `json:"max_tokens_field,omitempty"`
	SupportsTools     *bool    `json:"supports_tools,omitempty"`
	SupportsStreaming *bool    `json:"supports_streaming,omitempty"`
}

// modelLookupKeys returns lookup forms for a model ID, from most to least
// exact. Providers differ in whether catalog IDs include a vendor/provider
// prefix and in punctuation (for example deepseek-v4.1 vs deepseek-v4-1).
func modelLookupKeys(model string) []string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	base := lower
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	canonical := strings.NewReplacer(".", "", "_", "", "-", "", " ", "").Replace(base)
	keys := []string{trimmed, lower, base}
	if canonical != "" && canonical != base {
		keys = append(keys, canonical)
	}
	return keys
}

func canonicalModelKey(model string) string {
	keys := modelLookupKeys(model)
	if len(keys) == 0 {
		return ""
	}
	return keys[len(keys)-1]
}

func lookupModelProfile(models map[string]ThinkingProfile, model string) (ThinkingProfile, bool) {
	if len(models) == 0 {
		return ThinkingProfile{}, false
	}
	keys := modelLookupKeys(model)
	if len(keys) == 0 {
		return ThinkingProfile{}, false
	}
	for _, key := range keys {
		for name, profile := range models {
			if strings.TrimSpace(name) == key {
				return profile, true
			}
		}
	}
	for _, key := range keys {
		lowerKey := strings.ToLower(key)
		for name, profile := range models {
			if strings.ToLower(strings.TrimSpace(name)) == lowerKey {
				return profile, true
			}
		}
	}
	// Match provider/vendor-prefixed keys against unprefixed catalog IDs and
	// tolerate punctuation variants such as deepseek-v4.1 vs deepseek-v4-1.
	canonical := canonicalModelKey(model)
	if canonical == "" {
		return ThinkingProfile{}, false
	}
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if canonicalModelKey(name) == canonical {
			return models[name], true
		}
	}
	return ThinkingProfile{}, false
}

func lookupDetectedThinking(detected map[string]DetectedThinking, model string) (DetectedThinking, bool) {
	if len(detected) == 0 {
		return DetectedThinking{}, false
	}
	keys := modelLookupKeys(model)
	if len(keys) == 0 {
		return DetectedThinking{}, false
	}
	for _, key := range keys {
		for name, entry := range detected {
			if strings.TrimSpace(name) == key {
				return entry, true
			}
		}
	}
	for _, key := range keys {
		lowerKey := strings.ToLower(key)
		for name, entry := range detected {
			if strings.ToLower(strings.TrimSpace(name)) == lowerKey {
				return entry, true
			}
		}
	}
	canonical := canonicalModelKey(model)
	names := make([]string, 0, len(detected))
	for name := range detected {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if canonicalModelKey(name) == canonical {
			return detected[name], true
		}
	}
	return DetectedThinking{}, false
}

// ModelThinkingProfile resolves the effective thinking profile for a model.
// Explicit per-model configuration (including provider/vendor-prefixed alias
// keys) wins; otherwise reasoning metadata discovered from the provider
// catalog is converted into concrete levels for the UI and adapters.
func (c Config) ModelThinkingProfile(model string) ThinkingProfile {
	profile, _ := lookupModelProfile(c.Models, model)
	if len(profile.ThinkingLevels) > 0 {
		return profile
	}
	detected, ok := lookupDetectedThinking(c.DetectedThinking, model)
	if !ok {
		return profile
	}
	switch {
	case len(detected.Options) > 0:
		profile.ThinkingLevels = append([]string(nil), detected.Options...)
	case detected.Reasoning || detected.Toggle:
		profile.ThinkingLevels = []string{"none", "low", "medium", "high"}
	default:
		// The provider explicitly reported that reasoning is unavailable.
		profile.ThinkingLevels = []string{"none"}
	}
	return profile
}

// EffectiveContextWindow resolves the context window for a model. Explicit
// per-model configuration wins, then the global config value, then a caller
// fallback. When no explicit limit is supplied, runtime metadata discovered
// from the provider and built-in model-family detection are used before the
// 128k safety default.
func (c Config) EffectiveContextWindow(model string, fallback int) int {
	key := strings.TrimSpace(model)
	if p, ok := c.Models[key]; ok && p.ContextWindow > 0 {
		return p.ContextWindow
	}
	if p, ok := lookupModelProfile(c.Models, model); ok && p.ContextWindow > 0 {
		return p.ContextWindow
	}
	if c.ContextWindow > 0 {
		return c.ContextWindow
	}
	if fallback > 0 {
		return fallback
	}
	if c.DetectedContextWindows != nil {
		if window := c.DetectedContextWindows[key]; window > 0 {
			return window
		}
		for name, window := range c.DetectedContextWindows {
			if strings.EqualFold(strings.TrimSpace(name), key) && window > 0 {
				return window
			}
		}
		if canonical := canonicalModelKey(key); canonical != "" {
			names := make([]string, 0, len(c.DetectedContextWindows))
			for name := range c.DetectedContextWindows {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if canonicalModelKey(name) == canonical && c.DetectedContextWindows[name] > 0 {
					return c.DetectedContextWindows[name]
				}
			}
		}
	}
	if window := InferContextWindow(key); window > 0 {
		return window
	}
	return defaultContextWindow
}

// EffectiveMaxOutputTokens resolves the max output tokens for a model.
func (c Config) EffectiveMaxOutputTokens(model string, fallback int) int {
	if p, ok := lookupModelProfile(c.Models, model); ok && p.MaxOutputTokens > 0 {
		return p.MaxOutputTokens
	}
	if c.MaxOutputTokens > 0 {
		return c.MaxOutputTokens
	}
	if fallback > 0 {
		return fallback
	}
	return 0
}

// SecretValues returns the non-empty provider API key values loaded from
// configuration. Callers use these only to prevent accidental inheritance by
// child processes and diagnostics; the values are never persisted or logged.
func (c Config) SecretValues() []string {
	seen := make(map[string]struct{}, len(c.Providers))
	out := make([]string, 0, len(c.Providers))
	for _, provider := range c.Providers {
		key := strings.TrimSpace(provider.APIKey)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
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

// ensurePrivateDir creates dir when missing and restricts an existing
// configuration directory to mode 0700. The current directory and filesystem
// root are left untouched to avoid surprising chmod calls.
func ensurePrivateDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm() == 0700 {
		return nil
	}
	return os.Chmod(dir, 0700)
}

// LoadFile loads path, creating a secure default on first use. Environment
// variables in string values use os.ExpandEnv semantics; missing variables
// expand to an empty string. Expansion is in memory only.
func LoadFile(path string) (Config, error) {
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return Config{}, fmt.Errorf("create configuration directory: %w", err)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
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
