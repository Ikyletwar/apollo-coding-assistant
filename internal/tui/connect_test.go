package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

type connectFakeProvider struct{}

func (connectFakeProvider) Name() string            { return "fake" }
func (connectFakeProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }
func (connectFakeProvider) ChatStream(context.Context, provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	ch := make(chan provider.StreamEvent)
	close(ch)
	return ch, nil
}

func runConnectDetection(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected model detection command")
	}
	msg := cmd()
	sendMsg(m, msg)
}

func TestConnectDirectAutoDetectsAndPreservesEnvAndFiltersSecret(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("EXISTING_KEY", "sk-existing-secret")
	t.Setenv("APOLLO_CONNECT_KEY", "sk-secret-connect-key")
	t.Setenv("APOLLO_CONNECT_VISIBLE", "visible")
	path := filepath.Join(cfgHome, "apollo", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "provider": "existing",
  "model": "old-model",
  "providers": {
    "existing": {"type": "openai", "base_url": "https://existing.example/v1", "api_key": "$EXISTING_KEY"}
  },
  "unknown_section": {"preserved": true}
}`
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	boundary, err := tools.NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewBashTool(boundary)); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(agent.Config{
		Provider:    connectFakeProvider{},
		ActiveModel: "old-model",
		AppConfig:   cfg,
		Registry:    reg,
	})
	var detectedName, detectedBase, detectedKey string
	m := NewModel(Options{
		Agent:          ag,
		Config:         cfg,
		ActiveProvider: "existing",
		ActiveModel:    "old-model",
		Models: []ModelOption{
			{Provider: "existing", Model: "old-model", Label: "old-model"},
			{Provider: "custom", Model: "removed-model", Label: "removed-model"},
		},
		ProjectRoot: root,
		DetectModels: func(_ context.Context, providerName string, p config.Provider) ([]string, error) {
			detectedName, detectedBase, detectedKey = providerName, p.BaseURL, p.APIKey
			return []string{"claude-custom", "claude-other", "claude-custom"}, nil
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/connect custom anthropic https://custom.example/v1 $APOLLO_CONNECT_KEY")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.connectDetecting {
		t.Fatal("expected model detection to be running")
	}
	runConnectDetection(t, m, m.startConnectDetectionForTest())

	if detectedName != "custom" || detectedBase != "https://custom.example/v1" || detectedKey != "sk-secret-connect-key" {
		t.Fatalf("detect args = %q %q %q", detectedName, detectedBase, detectedKey)
	}
	if m.activeProvider != "custom" || m.activeModel != "claude-custom" {
		t.Fatalf("active = %q/%q, want custom/claude-custom", m.activeProvider, m.activeModel)
	}
	if ag.ActiveModel() != "claude-custom" {
		t.Fatalf("agent model = %q", ag.ActiveModel())
	}
	if got := m.opts.Config.Providers["custom"]; got.Type != "anthropic" || got.BaseURL != "https://custom.example/v1" || got.APIKey != "sk-secret-connect-key" {
		t.Fatalf("resolved custom provider = %+v", got)
	}
	if got := m.opts.Config.Providers["existing"].APIKey; got != "sk-existing-secret" {
		t.Fatalf("existing expanded key = %q", got)
	}
	// Auto-detected models replace the provider's stale options and dedupe.
	var customModels []string
	for _, opt := range m.opts.Models {
		if opt.Provider == "custom" {
			customModels = append(customModels, opt.Model)
		}
	}
	if strings.Join(customModels, ",") != "claude-custom,claude-other" {
		t.Fatalf("custom models = %v", customModels)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"$EXISTING_KEY"`, `"$APOLLO_CONNECT_KEY"`, `"unknown_section"`, `"preserved": true`, `"provider": "custom"`, `"model": "claude-custom"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config missing %q:\n%s", want, text)
		}
	}
	for _, secret := range []string{"sk-secret-connect-key", "sk-existing-secret"} {
		if strings.Contains(text, secret) {
			t.Fatalf("raw env secret %q was persisted to config:\n%s", secret, text)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config mode = %o", info.Mode().Perm())
	}
	if !strings.Contains(lastNoticeText(m), "Connected provider custom (Anthropic-compatible); auto-detected 2 model(s), active: claude-custom") {
		t.Fatalf("missing success notice: %q", lastNoticeText(m))
	}

	// Newly connected API key must be filtered from non-admin shell execution.
	bashAny, ok := reg.Get("bash")
	if !ok {
		t.Fatal("bash tool missing")
	}
	bash, ok := bashAny.(*tools.BashTool)
	if !ok {
		t.Fatal("bash tool has unexpected type")
	}
	sess := tools.NewSessionContext("s1", 1, tools.ModeAdmin, nil, nil)
	raw, _ := json.Marshal(map[string]string{
		"command": `printf '%s|%s|%s' "${APOLLO_CONNECT_KEY:-missing}" "${EXISTING_KEY:-missing}" "${APOLLO_CONNECT_VISIBLE:-missing}"`,
	})
	res, err := bash.ExecuteTrusted(context.Background(), sess, raw)
	if err != nil || res.IsError {
		t.Fatalf("trusted bash failed: err=%v res=%+v", err, res)
	}
	if res.Output != "missing|missing|visible" {
		t.Fatalf("secret filtering = %q, want missing|missing|visible", res.Output)
	}
}

func (m *Model) startConnectDetectionForTest() tea.Cmd {
	req, err := prepareConnect("custom", "anthropic", "https://custom.example/v1", "$APOLLO_CONNECT_KEY")
	if err != nil {
		return func() tea.Msg { return connectDetectedMsg{Err: err} }
	}
	return m.startConnectDetection(req, false)
}

func TestConnectFormFlowAutoDetectionAndMasking(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	path := filepath.Join(cfgHome, "apollo", "config.json")
	m := NewModel(Options{
		Config: config.Default(),
		DetectModels: func(_ context.Context, providerName string, p config.Provider) ([]string, error) {
			if providerName != "secret-provider" || p.Type != "anthropic" || p.BaseURL != "https://proxy.example.com/v1" || p.APIKey != "sk-form-secret" {
				return nil, errors.New("unexpected provider args")
			}
			return []string{"claude-form-model"}, nil
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 90, Height: 28})

	typeRunes(m, "/connect")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.connectForm == nil {
		t.Fatal("expected connect form to open")
	}
	if !strings.Contains(m.View(), "Connect Custom Provider") || !strings.Contains(m.View(), "Model is auto-detected") {
		t.Fatalf("form not rendered:\n%s", m.View())
	}

	// Name
	typeRunes(m, "secret-provider")
	// Move to type and toggle to Anthropic-compatible, default URL follows.
	sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.connectForm.apiType != "anthropic" || m.connectForm.baseURL != defaultAnthropicBaseURL {
		t.Fatalf("type toggle: type=%q base=%q", m.connectForm.apiType, m.connectForm.baseURL)
	}
	// Base URL
	sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeRunes(m, "https://proxy.example.com/v1")
	// API key (masked in rendered view)
	sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	typeRunes(m, "sk-form-secret")
	view := m.View()
	if strings.Contains(view, "sk-form-secret") {
		t.Fatalf("API key leaked unmasked in view:\n%s", view)
	}
	if !strings.Contains(view, "••••") {
		t.Fatalf("expected masked API key in view:\n%s", view)
	}
	// Enter on API key starts auto-detection (no model field).
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.connectForm == nil || !m.connectForm.busy || !m.connectDetecting {
		t.Fatalf("expected busy detection state, form=%+v detecting=%v", m.connectForm, m.connectDetecting)
	}
	runConnectDetection(t, m, m.startConnectDetectionForTestForm(t))
	if m.connectForm != nil {
		t.Fatalf("expected form closed after save, err=%q", m.connectForm.err)
	}
	if m.activeProvider != "secret-provider" || m.activeModel != "claude-form-model" {
		t.Fatalf("active = %q/%q", m.activeProvider, m.activeModel)
	}
	if m.opts.Config.Providers["secret-provider"].APIKey != "sk-form-secret" {
		t.Fatalf("saved provider = %+v", m.opts.Config.Providers["secret-provider"])
	}
	if !strings.Contains(lastNoticeText(m), "Connected provider secret-provider (Anthropic-compatible); auto-detected 1 model(s)") {
		t.Fatalf("missing success notice: %q", lastNoticeText(m))
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file not saved: %v", err)
	}
}

func (m *Model) startConnectDetectionForTestForm(t *testing.T) tea.Cmd {
	t.Helper()
	f := m.connectForm
	if f == nil {
		return func() tea.Msg { return connectDetectedMsg{Err: errors.New("no form")} }
	}
	req, err := prepareConnect(f.name, f.apiType, f.baseURL, f.apiKey)
	if err != nil {
		return func() tea.Msg { return connectDetectedMsg{Err: err} }
	}
	return m.startConnectDetection(req, true)
}

func TestConnectDetectionFailureDoesNotSaveConfig(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	path := filepath.Join(cfgHome, "apollo", "config.json")
	m := NewModel(Options{
		Config: config.Default(),
		DetectModels: func(context.Context, string, config.Provider) ([]string, error) {
			return nil, errors.New("HTTP 401")
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 90, Height: 28})
	typeText(m, "/connect broken openai https://broken.example/v1 -")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	runConnectDetection(t, m, m.startConnectDetectionForTestBroken())
	if m.activeProvider != "" || m.connectDetecting {
		t.Fatalf("failed detection changed state: provider=%q detecting=%v", m.activeProvider, m.connectDetecting)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed detection must not write config, stat err=%v", err)
	}
	if !strings.Contains(lastNoticeText(m), "Connect failed: auto-detect models: HTTP 401") {
		t.Fatalf("missing failure notice: %q", lastNoticeText(m))
	}

	// Empty catalog also fails without saving.
	m.opts.DetectModels = func(context.Context, string, config.Provider) ([]string, error) {
		return []string{" ", ""}, nil
	}
	typeText(m, "/connect empty openai https://empty.example/v1 -")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	runConnectDetection(t, m, m.startConnectDetectionForTestEmpty())
	if !strings.Contains(lastNoticeText(m), "provider returned no models") {
		t.Fatalf("missing empty-catalog notice: %q", lastNoticeText(m))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("empty detection must not write config, stat err=%v", err)
	}
}

func (m *Model) startConnectDetectionForTestBroken() tea.Cmd {
	req, _ := prepareConnect("broken", "openai", "https://broken.example/v1", "")
	return m.startConnectDetection(req, false)
}

func (m *Model) startConnectDetectionForTestEmpty() tea.Cmd {
	req, _ := prepareConnect("empty", "openai", "https://empty.example/v1", "")
	return m.startConnectDetection(req, false)
}

func TestConnectFormCancelAndDirectUsageErrors(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := NewModel(Options{Config: config.Default()})
	sendMsg(m, tea.WindowSizeMsg{Width: 90, Height: 28})

	typeRunes(m, "/connect")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.connectForm == nil {
		t.Fatal("form did not open")
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.connectForm != nil {
		t.Fatal("Esc did not cancel form")
	}
	if !strings.Contains(m.View(), "Provider setup canceled") {
		t.Fatalf("missing cancel notice:\n%s", m.View())
	}

	typeText(m, "/connect only-name")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.connectForm != nil || !strings.Contains(m.View(), "Usage: /connect") {
		t.Fatalf("expected usage error:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "<name> <openai|anthropic> <base_url> <api_key|->") {
		t.Fatalf("usage should not require a model:\n%s", m.View())
	}
}

func TestConnectDirectAllowsEmptyAPIKeyForLocalEndpoint(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	m := NewModel(Options{
		Config: config.Default(),
		DetectModels: func(_ context.Context, _ string, p config.Provider) ([]string, error) {
			if p.APIKey != "" || p.BaseURL != "http://localhost:1234/v1" || p.Type != "openai" {
				t.Fatalf("provider = %+v", p)
			}
			return []string{"qwen-local"}, nil
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 90, Height: 28})
	typeText(m, "/connect local openai http://localhost:1234/v1 -")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	runConnectDetection(t, m, m.startConnectDetectionForTestLocal())
	if m.activeProvider != "local" || m.activeModel != "qwen-local" {
		t.Fatalf("active = %q/%q", m.activeProvider, m.activeModel)
	}
	if got := m.opts.Config.Providers["local"]; got.APIKey != "" || got.BaseURL != "http://localhost:1234/v1" || got.Type != "openai" {
		t.Fatalf("local provider = %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(cfgHome, "apollo", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "api_key") {
		t.Fatalf("empty API key should be omitted:\n%s", data)
	}
}

func (m *Model) startConnectDetectionForTestLocal() tea.Cmd {
	req, _ := prepareConnect("local", "openai", "http://localhost:1234/v1", "")
	return m.startConnectDetection(req, false)
}

func TestConnectRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name, apiType, baseURL, apiKey string
	}{
		{"", "openai", "https://x.example/v1", ""},
		{"bad name", "openai", "https://x.example/v1", ""},
		{"bad/name", "openai", "https://x.example/v1", ""},
		{"name", "gemini", "https://x.example/v1", ""},
		{"name", "openai", "ftp://x.example/v1", ""},
		{"name", "openai", "not-a-url", ""},
	}
	for _, tc := range cases {
		if _, err := prepareConnect(tc.name, tc.apiType, tc.baseURL, tc.apiKey); err == nil {
			t.Fatalf("expected error for %+v", tc)
		}
	}
}

func TestDefaultSlashCommandsIncludesConnect(t *testing.T) {
	found := false
	for _, cmd := range DefaultSlashCommands() {
		if cmd.Name == "/connect" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("autocomplete metadata missing /connect")
	}
}

func TestConnectSchedulesCatalogRefreshWithUpdatedConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var refreshedCfg config.Config
	refreshCalls := 0
	m := NewModel(Options{
		Config: config.Default(),
		DetectModels: func(context.Context, string, config.Provider) ([]string, error) {
			return []string{"m1", "m2"}, nil
		},
		RefreshModels: func(_ context.Context, cfg config.Config, activeProvider, activeModel string) ([]ModelOption, map[string]int, error) {
			refreshCalls++
			refreshedCfg = cfg
			if activeProvider != "live" || activeModel != "m1" {
				t.Fatalf("refresh active=%q/%q, want live/m1", activeProvider, activeModel)
			}
			return []ModelOption{{Provider: "live", Model: "m1", Label: "m1", ContextWindow: 1000}}, map[string]int{"m1": 1000}, nil
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	typeText(m, "/connect live openai https://live.example/v1 -")
	next, detectCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
	if detectCmd == nil {
		t.Fatal("expected detection command")
	}
	msg := detectCmd()
	next, refreshCmd := m.Update(msg)
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
	if refreshCmd == nil {
		t.Fatal("expected scheduled catalog refresh after connect")
	}
	if _, ok := refreshCmd().(ModelsRefreshedMsg); !ok {
		t.Fatal("expected ModelsRefreshedMsg")
	}
	if refreshCalls != 1 {
		t.Fatalf("refresh calls = %d", refreshCalls)
	}
	if _, ok := refreshedCfg.Providers["live"]; !ok {
		t.Fatalf("refresh config missing newly connected provider: %+v", refreshedCfg.Providers)
	}
}
