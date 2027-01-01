package tui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	defaultOpenAIBaseURL    = "https://api.openai.com/v1"
	defaultAnthropicBaseURL = "https://api.anthropic.com/v1"
	connectFieldCount       = 4
	connectDetectTimeout    = 15 * time.Second
)

type connectField int

const (
	connectFieldName connectField = iota
	connectFieldType
	connectFieldBaseURL
	connectFieldAPIKey
)

type connectFormState struct {
	active  connectField
	name    string
	apiType string
	baseURL string
	apiKey  string
	err     string
	busy    bool
}

type connectRequest struct {
	Name     string
	Raw      config.Provider
	Resolved config.Provider
}

type connectDetectedMsg struct {
	Request  *connectRequest
	Models   []string
	Err      error
	FromForm bool
}

func (m *Model) openConnectForm() {
	if m.pickerKind != PickerNone {
		m.closeActivePicker(false)
	}
	m.connectForm = &connectFormState{
		apiType: "openai",
		baseURL: defaultOpenAIBaseURL,
	}
	m.input.Reset()
	m.clearAutocomplete()
	m.refreshViewport(true)
}

func (m *Model) closeConnectForm() {
	m.connectForm = nil
}

func cmdConnect(m *Model, rest string) SlashActionOutcome {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot connect a provider while the agent or a command is running. Press Esc first."}
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return SlashActionOutcome{Handled: true, OpenConnectForm: true}
	}
	args := strings.Fields(rest)
	if len(args) != connectFieldCount {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Usage: /connect or /connect <name> <openai|anthropic> <base_url> <api_key|->"}
	}
	req, err := prepareConnect(args[0], args[1], args[2], normalizeConnectAPIKey(args[3]))
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Connect failed: " + err.Error()}
	}
	return SlashActionOutcome{Handled: true, PendingConnect: req}
}

func normalizeConnectAPIKey(value string) string {
	value = strings.TrimSpace(value)
	if value == "-" || value == `""` || value == "''" {
		return ""
	}
	return value
}

func connectTypeDisplay(apiType string) string {
	switch normalizeConnectType(apiType) {
	case "anthropic":
		return "Anthropic"
	default:
		return "OpenAI"
	}
}

func normalizeConnectType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "openai", "openai-compatible", "openai compatible", "openai_compatible":
		return "openai"
	case "anthropic", "anthropic-compatible", "anthropic compatible", "anthropic_compatible":
		return "anthropic"
	default:
		return ""
	}
}

func defaultBaseURLForConnectType(apiType string) string {
	if normalizeConnectType(apiType) == "anthropic" {
		return defaultAnthropicBaseURL
	}
	return defaultOpenAIBaseURL
}

func prepareConnect(name, apiType, baseURL, apiKey string) (*connectRequest, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("provider name is required")
	}
	if len(name) > 64 {
		return nil, fmt.Errorf("provider name must be 64 characters or fewer")
	}
	if strings.ContainsAny(name, " \t\r\n/") {
		return nil, fmt.Errorf("provider name must not contain whitespace or '/'")
	}
	normalizedType := normalizeConnectType(apiType)
	if normalizedType == "" {
		return nil, fmt.Errorf("API type must be openai or anthropic")
	}
	rawBaseURL := strings.TrimSpace(baseURL)
	if rawBaseURL == "" {
		rawBaseURL = defaultBaseURLForConnectType(normalizedType)
	}
	rawBaseURL = strings.TrimRight(rawBaseURL, "/")
	expandedBaseURL := strings.TrimRight(strings.TrimSpace(os.ExpandEnv(rawBaseURL)), "/")
	if err := validateConnectBaseURL(expandedBaseURL); err != nil {
		return nil, err
	}
	rawAPIKey := strings.TrimSpace(apiKey)
	expandedAPIKey := strings.TrimSpace(os.ExpandEnv(rawAPIKey))
	return &connectRequest{
		Name: name,
		Raw:  config.Provider{Type: normalizedType, BaseURL: rawBaseURL, APIKey: rawAPIKey},
		Resolved: config.Provider{
			Type:    normalizedType,
			BaseURL: expandedBaseURL,
			APIKey:  expandedAPIKey,
		},
	}, nil
}

func (m *Model) startConnectDetection(req *connectRequest, fromForm bool) tea.Cmd {
	detect := m.opts.DetectModels
	ctx := m.parentContext()
	return func() tea.Msg {
		if detect == nil {
			return connectDetectedMsg{Request: req, Err: fmt.Errorf("model auto-detection is unavailable"), FromForm: fromForm}
		}
		detectCtx, cancel := context.WithTimeout(ctx, connectDetectTimeout)
		defer cancel()
		models, err := detect(detectCtx, req.Name, req.Resolved)
		return connectDetectedMsg{Request: req, Models: models, Err: err, FromForm: fromForm}
	}
}

func (m *Model) handleConnectDetected(ev connectDetectedMsg) (tea.Model, tea.Cmd) {
	if ev.Request == nil {
		m.connectDetecting = false
		return m, nil
	}
	if ev.FromForm && m.connectForm == nil {
		m.connectDetecting = false
		return m, nil
	}
	if ev.FromForm {
		m.connectForm.busy = false
	}
	m.connectDetecting = false
	notice, err := m.completeConnectRequest(ev.Request, ev.Models, ev.Err)
	if err != nil {
		if ev.FromForm && m.connectForm != nil {
			m.connectForm.err = err.Error()
			m.refreshViewport(true)
		} else {
			m.appendNotice("Connect failed: "+err.Error(), true)
			m.refreshViewport(true)
		}
		return m, nil
	}
	if ev.FromForm {
		m.connectForm = nil
	}
	m.appendNotice(notice, false)
	m.refreshViewport(true)
	return m, m.refreshModelsCmd(false)
}

func (m *Model) completeConnectRequest(req *connectRequest, models []string, detectErr error) (string, error) {
	if req == nil {
		return "", fmt.Errorf("missing provider configuration")
	}
	if detectErr != nil {
		return "", fmt.Errorf("auto-detect models: %w", detectErr)
	}
	ids := uniqueModelIDs(models)
	if len(ids) == 0 {
		return "", fmt.Errorf("auto-detect models: provider returned no models")
	}
	selected := ids[0]

	tempCfg := m.opts.Config
	tempCfg.Providers = cloneProviders(tempCfg.Providers)
	tempCfg.Providers[req.Name] = req.Resolved
	tempCfg.Provider = req.Name
	tempCfg.Model = selected
	p, err := provider.BuildFromConfig(tempCfg, req.Name, nil)
	if err != nil {
		return "", err
	}
	if err := config.SaveProvider(configFilePath(), req.Name, req.Raw, true, selected); err != nil {
		return "", err
	}

	m.opts.Config.Providers = tempCfg.Providers
	m.opts.Config.Provider = req.Name
	m.opts.Config.Model = selected
	m.modelCatalogVersion++
	// Merge detected models into the picker immediately. The background catalog
	// refresh is scheduled separately and will drop models the provider removes.
	merged := make([]ModelOption, 0, len(m.opts.Models)+len(ids))
	for _, opt := range m.opts.Models {
		if opt.Provider != req.Name {
			merged = append(merged, opt)
		}
	}
	for _, id := range ids {
		merged = append(merged, ModelOption{
			Provider:      req.Name,
			Model:         id,
			Label:         id,
			ContextWindow: m.opts.Config.EffectiveContextWindow(id, 0),
		})
	}
	m.updateModelCatalog(merged)
	if m.opts.Agent != nil {
		m.opts.Agent.SetProvider(p)
	}
	m.activeProvider = req.Name
	if err := m.selectModel(req.Name, selected); err != nil {
		return "", err
	}
	if m.opts.Agent != nil {
		m.opts.Agent.SetSecretValues(m.opts.Config.SecretValues())
	}
	return fmt.Sprintf("Connected provider %s (%s-compatible); auto-detected %d model(s), active: %s. Saved to %s.",
		req.Name, connectTypeDisplay(req.Resolved.Type), len(ids), selected, configFilePath()), nil
}

func uniqueModelIDs(models []string) []string {
	seen := make(map[string]bool, len(models))
	out := make([]string, 0, len(models))
	for _, raw := range models {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func cloneProviders(in map[string]config.Provider) map[string]config.Provider {
	out := make(map[string]config.Provider, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func validateConnectBaseURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("base URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("base URL must be a valid http:// or https:// URL")
	}
	return nil
}

func (m *Model) handleConnectKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.connectForm
	if f == nil {
		return m, nil
	}
	if f.busy {
		if key.Type == tea.KeyEsc || key.String() == "esc" {
			m.connectForm = nil
			m.connectDetecting = false
			m.appendNotice("Provider setup canceled.", false)
			m.refreshViewport(true)
		}
		return m, nil
	}
	switch {
	case key.Type == tea.KeyEsc || key.String() == "esc":
		m.connectForm = nil
		m.appendNotice("Provider setup canceled.", false)
		m.refreshViewport(true)
		return m, nil

	case key.Type == tea.KeyTab || key.Type == tea.KeyDown || key.String() == "down":
		f.active = connectField((int(f.active) + 1) % connectFieldCount)
		f.err = ""
		return m, nil

	case key.String() == "shift+tab" || key.Type == tea.KeyUp || key.String() == "up":
		f.active = connectField((int(f.active) + connectFieldCount - 1) % connectFieldCount)
		f.err = ""
		return m, nil

	case key.Type == tea.KeyLeft || key.String() == "left" || key.Type == tea.KeyRight || key.String() == "right":
		if f.active == connectFieldType {
			m.toggleConnectType()
		}
		return m, nil

	case key.Type == tea.KeyCtrlU || key.String() == "ctrl+u":
		if f.active != connectFieldType {
			m.setConnectFieldValue("")
		}
		f.err = ""
		return m, nil

	case key.Type == tea.KeyBackspace || key.String() == "backspace":
		if f.active != connectFieldType {
			runes := []rune(m.connectFieldValue())
			if len(runes) > 0 {
				m.setConnectFieldValue(string(runes[:len(runes)-1]))
			}
			f.err = ""
		}
		return m, nil

	case key.Type == tea.KeyEnter || key.String() == "enter":
		if f.active == connectFieldAPIKey {
			req, err := prepareConnect(f.name, f.apiType, f.baseURL, f.apiKey)
			if err != nil {
				f.err = err.Error()
				return m, nil
			}
			if m.opts.DetectModels == nil {
				f.err = "Model auto-detection is unavailable."
				return m, nil
			}
			f.busy = true
			f.err = ""
			m.connectDetecting = true
			return m, m.startConnectDetection(req, true)
		}
		f.active++
		f.err = ""
		return m, nil

	case key.Type == tea.KeyRunes:
		if len(key.Runes) > 0 {
			if f.active == connectFieldType && strings.TrimSpace(string(key.Runes)) == "" {
				m.toggleConnectType()
				return m, nil
			}
			if f.active != connectFieldType {
				m.setConnectFieldValue(m.connectFieldValue() + string(key.Runes))
				f.err = ""
			}
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) toggleConnectType() {
	f := m.connectForm
	if f == nil {
		return
	}
	prevDefault := defaultBaseURLForConnectType(f.apiType)
	if normalizeConnectType(f.apiType) == "anthropic" {
		f.apiType = "openai"
	} else {
		f.apiType = "anthropic"
	}
	nextDefault := defaultBaseURLForConnectType(f.apiType)
	if strings.TrimSpace(f.baseURL) == "" || strings.TrimRight(strings.TrimSpace(f.baseURL), "/") == strings.TrimRight(prevDefault, "/") {
		f.baseURL = nextDefault
	}
	f.err = ""
}

func (m *Model) connectFieldValue() string {
	f := m.connectForm
	if f == nil {
		return ""
	}
	switch f.active {
	case connectFieldName:
		return f.name
	case connectFieldType:
		return f.apiType
	case connectFieldBaseURL:
		return f.baseURL
	case connectFieldAPIKey:
		return f.apiKey
	default:
		return ""
	}
}

func (m *Model) setConnectFieldValue(value string) {
	f := m.connectForm
	if f == nil {
		return
	}
	switch f.active {
	case connectFieldName:
		f.name = value
	case connectFieldType:
		f.apiType = value
	case connectFieldBaseURL:
		f.baseURL = value
	case connectFieldAPIKey:
		f.apiKey = value
	}
}

func maskAPIKey(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) > 24 {
		runes = runes[:24]
	}
	return strings.Repeat("•", len(runes))
}

func connectFieldLabel(field connectField) string {
	switch field {
	case connectFieldName:
		return "Name"
	case connectFieldType:
		return "API type"
	case connectFieldBaseURL:
		return "Base URL"
	case connectFieldAPIKey:
		return "API key"
	default:
		return ""
	}
}

func connectFieldDisplay(f *connectFormState, field connectField) (value, placeholder string) {
	if f == nil {
		return "", ""
	}
	switch field {
	case connectFieldName:
		return f.name, "e.g. my-provider"
	case connectFieldType:
		if normalizeConnectType(f.apiType) == "anthropic" {
			return "Anthropic-compatible (anthropic)", ""
		}
		return "OpenAI-compatible (openai)", ""
	case connectFieldBaseURL:
		return f.baseURL, defaultBaseURLForConnectType(f.apiType)
	case connectFieldAPIKey:
		return maskAPIKey(f.apiKey), "sk-... or $ENV_VAR (optional for local endpoints)"
	default:
		return "", ""
	}
}

func (m *Model) renderConnectForm() string {
	f := m.connectForm
	modalW := minInt(maxInt(m.width-4, 24), 86)
	if modalW > m.width {
		modalW = m.width
	}
	innerW := maxInt(modalW-6, 8)
	var b strings.Builder
	b.WriteString(m.styles.ModalHeading.Render(truncateText("Connect Custom Provider", innerW)))
	b.WriteString("\n\n")
	for field := connectField(0); field < connectFieldCount; field++ {
		value, placeholder := connectFieldDisplay(f, field)
		if value == "" {
			value = placeholder
		}
		line := fmt.Sprintf("%-10s %s", connectFieldLabel(field)+":", value)
		line = truncateText(line, innerW)
		if field == f.active {
			if pad := innerW - lipgloss.Width(line); pad > 0 {
				line += strings.Repeat(" ", pad)
			}
			b.WriteString(m.styles.PickerSelect.Render("› " + line))
		} else {
			b.WriteString(m.styles.PickerRow.Render("  " + line))
		}
		if field < connectFieldAPIKey {
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n\n")
	b.WriteString(m.styles.ModalHint.Render(truncateText("Model is auto-detected from the provider's /models endpoint.", innerW)))
	if f.busy {
		b.WriteString("\n")
		b.WriteString(m.styles.ModalHint.Render(truncateText("Detecting models…", innerW)))
	}
	if strings.TrimSpace(f.err) != "" {
		b.WriteString("\n\n")
		b.WriteString(m.styles.ErrorStyle.Render(truncateText(f.err, innerW)))
	}
	b.WriteString("\n\n")
	b.WriteString(m.styles.ModalHint.Render(truncateText("Tab/↑↓ move · ←→ toggle type · Enter connect · Ctrl+U clear · Esc cancel", innerW)))
	modal := m.styles.ModalBox.Render(b.String())
	return lipgloss.PlaceHorizontal(m.width, lipgloss.Center, modal)
}
