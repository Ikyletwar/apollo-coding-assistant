// Command apollo is the terminal coding-agent entrypoint. It wires together
// configuration, SQLite session storage, providers, tools, the system prompt,
// and the full-screen TUI, and also supports one-shot headless/pipe execution.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/apollo-cli/apollo/internal/tui"
)

const (
	version                  = "1.0.0"
	sessionIDTitleMaxRunes   = 60
	headlessStdinBannerStart = "Piped input:"
)

var cliSessionSeq atomic.Uint64

const usageText = `Apollo — token-efficient terminal AI coding agent

Usage:
  apollo                         Launch the full-screen TUI
  apollo -p "instruction"        Run headless one-shot mode, print answer to stdout
  cat file | apollo -p "analyze" Run headless with piped stdin as extra context
  apollo --continue              Continue the most recent saved session
  apollo --session <id>          Resume a specific saved SQLite session
  apollo --mode <mode>           Override permission mode: plan|normal|yolo|admin
  apollo --json                  Print machine-readable JSON in headless mode
  apollo --version               Print version
  apollo --help                  Show this help

Environment:
  XDG_CONFIG_HOME / HOME determine where ~/.config/apollo/config.json and
  ~/.config/apollo/sessions.db live.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code := run(ctx, os.Args[1:], os.Stdin, isTerminalFile(os.Stdin), os.Stdout, os.Stderr)
	if code != 0 {
		os.Exit(code)
	}
}

type cliOptions struct {
	prompt          string
	continueSession bool
	sessionID       string
	mode            string
	jsonOutput      bool
	showVersion     bool
	debugLog        string
}

func parseFlags(args []string, stderr io.Writer) (cliOptions, error) {
	fs := flag.NewFlagSet("apollo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usageText)
	}

	var opts cliOptions
	fs.StringVar(&opts.prompt, "p", "", "Run a one-shot headless prompt and print the final answer to stdout")
	fs.BoolVar(&opts.continueSession, "continue", false, "Continue the most recent saved session")
	fs.StringVar(&opts.sessionID, "session", "", "Resume a specific saved SQLite session ID")
	fs.StringVar(&opts.mode, "mode", "", "Override permission mode: plan, normal, yolo, or admin")
	fs.BoolVar(&opts.jsonOutput, "json", false, "Print machine-readable JSON results in headless mode")
	fs.BoolVar(&opts.showVersion, "version", false, "Print version and exit")
	fs.StringVar(&opts.debugLog, "debug-log", "", "Append redacted structured JSON diagnostics to this file")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if strings.TrimSpace(opts.prompt) == "" && fs.NArg() > 0 {
		opts.prompt = strings.Join(fs.Args(), " ")
	}
	if opts.continueSession && strings.TrimSpace(opts.sessionID) != "" {
		return opts, fmt.Errorf("--continue and --session cannot be used together")
	}
	if strings.TrimSpace(opts.mode) != "" {
		if _, ok := tools.ParsePermissionMode(strings.ToLower(strings.TrimSpace(opts.mode))); !ok {
			return opts, fmt.Errorf("invalid --mode %q (expected plan, normal, yolo, or admin)", opts.mode)
		}
	}
	return opts, nil
}

// run executes the CLI and returns a process exit code. It is separated from
// main so flag parsing, headless/pipe behavior, and session resume can be tested
// without spawning a subprocess or the full-screen Bubble Tea renderer.
func run(ctx context.Context, args []string, stdin io.Reader, stdinTTY bool, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}

	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 2
	}
	if opts.showVersion {
		fmt.Fprintf(stdout, "apollo %s\n", version)
		return 0
	}

	headless := strings.TrimSpace(opts.prompt) != "" || !stdinTTY
	var promptText string
	if headless {
		promptText, err = buildHeadlessPrompt(opts.prompt, stdin, stdinTTY)
		if err != nil {
			fmt.Fprintf(stderr, "apollo: %v\n", err)
			return 1
		}
	}

	globalDir, err := resolveGlobalConfigDir()
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	configPath := filepath.Join(globalDir, "config.json")
	cfg, err := config.LoadFile(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}

	permissionMode, err := resolvePermissionMode(cfg, opts.mode)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}

	providerName, model, err := resolveActiveModel(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v (config: %s)\n", err, configPath)
		return 1
	}
	prov, err := provider.BuildFromConfig(cfg, providerName, nil)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: build provider %q: %v\n", providerName, err)
		return 1
	}
	// Interactive mode starts from the last cached provider catalog for instant
	// rendering, then refreshes live in the TUI background. Headless mode never
	// makes an extra startup request and relies on explicit config plus
	// model-family detection.
	var initialModelOptions []tui.ModelOption
	var modelRefresher func(context.Context, config.Config, string, string) ([]tui.ModelOption, map[string]int, error)
	if !headless {
		cache := loadModelCatalogCache(modelCatalogCachePath(globalDir))
		catalogs := catalogsFromModelCache(cache)
		cfg.DetectedContextWindows = mergeDetectedContextWindows(cfg.DetectedContextWindows, flattenCatalogContextWindows(catalogs))
		cfg.DetectedThinking = copyDetectedThinking(flattenCatalogThinking(catalogs))
		initialModelOptions = buildModelOptionsFromCatalogs(cfg, providerName, model, catalogs)
		modelRefresher = newModelCatalogRefresher(globalDir)
	}

	projectRoot, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "apollo: resolve working directory: %v\n", err)
		return 1
	}
	projectRoot, err = resolveProjectRoot(projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: resolve project root: %v\n", err)
		return 1
	}

	if err := os.MkdirAll(globalDir, 0700); err != nil {
		fmt.Fprintf(stderr, "apollo: create config directory: %v\n", err)
		return 1
	}
	if err := os.Chmod(globalDir, 0700); err != nil {
		fmt.Fprintf(stderr, "apollo: restrict config directory: %v\n", err)
		return 1
	}
	storePath := filepath.Join(globalDir, "sessions.db")
	store, err := db.Open(storePath)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: open session store: %v\n", err)
		return 1
	}
	defer store.Close()

	sess, resumed, err := resolveSession(store, opts, headless, promptText)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}

	boundary, err := tools.NewBoundary(projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	locks := tools.NewFileLockMap()
	mcpServers := make([]mcp.ServerConfig, 0, len(cfg.MCPServers))
	for name, s := range cfg.MCPServers {
		mcpServers = append(mcpServers, mcp.ServerConfig{
			Name: name, Transport: mcp.Transport(s.Type), Command: s.Command, Args: s.Args,
			Env: s.Env, PassEnv: s.PassEnv, Dir: s.Dir, URL: s.URL, Headers: s.Headers,
			TimeoutSec: s.TimeoutSec, ConnectTimeoutSec: s.ConnectTimeoutSec, Disabled: s.Disabled,
			MaxDescLen: s.MaxDescLen, MaxTools: s.MaxTools, MaxSchemaBytes: s.MaxSchemaBytes,
			Trusted: s.Trusted, AllowedTools: s.AllowedTools,
		})
	}
	mcpClient := mcp.NewClient(mcpServers, nil)
	mcpClient.SetSecretEnvValues(cfg.SecretValues())
	defer mcpClient.Close()
	providers := map[string]provider.Provider{providerName: prov}
	for name := range cfg.Providers {
		if name == providerName {
			continue
		}
		if p, buildErr := provider.BuildFromConfig(cfg, name, nil); buildErr == nil {
			providers[name] = p
		}
	}
	router := provider.NewRouter(provider.ModelRef{Provider: providerName, Model: model}, providers)
	runner := &providerSubagentRunner{prov: prov, defaultModel: model, router: router, cfg: cfg}
	registry, err := tools.NewDefaultPhase6WithMCPRegistry(
		boundary,
		locks,
		globalDir,
		runner,
		model,
		cfg.SubagentModel,
		mcpClient,
	)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: register tools: %v\n", err)
		return 1
	}
	registry.SetSubagentMaxParallelToolCalls(cfg.MaxParallelToolCalls)
	registry.SetBashSecretValues(cfg.SecretValues())

	skillReport, err := prompt.DiscoverSkillsReport(globalDir, projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: discover skills: %v\n", err)
		return 1
	}
	for _, warning := range skillReport.Warnings {
		fmt.Fprintf(stderr, "apollo: skills warning: %s\n", warning)
	}
	sysPrompt, err := prompt.Build(prompt.BuildOptions{
		ProjectRoot:     projectRoot,
		GlobalConfigDir: globalDir,
		Skills:          skillReport.Skills,
	})
	if err != nil {
		fmt.Fprintf(stderr, "apollo: build system prompt: %v\n", err)
		return 1
	}
	for _, warning := range sysPrompt.Instructions.Warnings {
		fmt.Fprintf(stderr, "apollo: instructions warning: %s\n", warning)
	}
	if sysPrompt.Truncated {
		fmt.Fprintln(stderr, "apollo: note: instruction hierarchy was truncated to fit the configured token budget")
	}

	contextManager := agent.NewContextManager(agent.ContextConfig{
		// Zero lets each request resolve the context window for the active
		// model from config, provider metadata, or model-family detection.
		MaxContextTokens: 0,
		CompactModel:     cfg.CompactModel,
		DefaultModel:     model,
		Completer: providerCompactionCompleter{
			router:       router,
			prov:         prov,
			defaultModel: model,
		},
	})
	queue := agent.NewPromptQueue()

	debugLogPath := strings.TrimSpace(opts.debugLog)
	if debugLogPath == "" {
		debugLogPath = strings.TrimSpace(os.Getenv("APOLLO_DEBUG_LOG"))
	}
	var debugLogFile *os.File
	if debugLogPath != "" {
		debugLogFile, err = os.OpenFile(debugLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			fmt.Fprintf(stderr, "apollo: open debug log: %v\n", err)
			return 1
		}
		defer debugLogFile.Close()
	}

	ag := agent.New(agent.Config{
		Router:           router,
		Provider:         prov,
		Registry:         registry,
		Boundary:         boundary,
		Locks:            locks,
		Queue:            queue,
		ContextManager:   contextManager,
		Store:            store,
		SessionID:        sess.ID,
		ActiveModel:      model,
		MaxContextTokens: 0,
		AppConfig:        cfg,
		PermissionMode:   permissionMode,
		SystemPrefix:     sysPrompt.CacheablePrefix,
		SystemSuffix:     sysPrompt.DynamicSuffix,
		ThinkingLevel:    provider.ThinkingNone,
		DebugLog:         debugLogFile,
	})

	var pins []string
	if resumed {
		history, loadedPins, nextTurn, warnings, loadErr := loadSessionState(store, sess.ID)
		if loadErr != nil {
			fmt.Fprintf(stderr, "apollo: load session %s: %v\n", sess.ID, loadErr)
			return 1
		}
		for _, warning := range warnings {
			fmt.Fprintf(stderr, "apollo: session warning: %s\n", warning)
		}
		ag.RestoreSession(sess.ID, history, loadedPins, nextTurn)
		pins = loadedPins
	} else {
		ag.NewSession(sess.ID)
		ag.SetPins(nil)
	}

	if headless {
		ag.SetApprovalFunc(cliApprovalFunc(stderr))
		return runHeadless(ctx, ag, promptText, stdout, stderr, opts.jsonOutput)
	}

	return runTUI(ctx, tui.Options{
		Agent:            ag,
		Queue:            queue,
		Store:            store,
		Locks:            locks,
		Config:           cfg,
		MCPClient:        mcpClient,
		ProjectRoot:      projectRoot,
		GlobalConfigDir:  globalDir,
		SessionID:        sess.ID,
		SessionTitle:     sess.Title,
		ActiveProvider:   providerName,
		ActiveModel:      model,
		Models:           initialModelOptions,
		RefreshModels:    modelRefresher,
		DetectModels:     fetchProviderModelsWithError,
		PermissionMode:   permissionMode,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 0,
		UsedContext:      ag.ContextUsed(),
		InitialPins:      pins,
	}, sess, resumed, stderr)
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func resolveGlobalConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "apollo"), nil
}

func resolvePermissionMode(cfg config.Config, override string) (tools.PermissionMode, error) {
	raw := strings.TrimSpace(override)
	if raw == "" {
		raw = strings.TrimSpace(cfg.PermissionMode)
	}
	if raw == "" {
		return tools.ModeNormal, nil
	}
	mode, ok := tools.ParsePermissionMode(strings.ToLower(raw))
	if !ok {
		return "", fmt.Errorf("invalid permission_mode %q in configuration (expected plan, normal, yolo, or admin)", raw)
	}
	return mode, nil
}

func resolveProjectRoot(wd string) (string, error) {
	if strings.TrimSpace(wd) == "" {
		return "", fmt.Errorf("working directory is empty")
	}
	abs, err := filepath.Abs(wd)
	if err != nil {
		return "", err
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return eval, nil
	}
	return abs, nil
}

// resolveActiveModel validates the configured provider/model pair. When a
// single provider or model is configured, it is selected automatically.
func resolveActiveModel(cfg config.Config) (string, string, error) {
	providerName := strings.TrimSpace(cfg.Provider)
	if providerName == "" && len(cfg.Providers) == 1 {
		for name := range cfg.Providers {
			providerName = strings.TrimSpace(name)
		}
	}
	if providerName == "" {
		return "", "", fmt.Errorf("no provider configured; set \"provider\" (or configure exactly one provider) in config.json")
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" && len(cfg.Models) == 1 {
		for name := range cfg.Models {
			model = strings.TrimSpace(name)
		}
	}
	if model == "" {
		return "", "", fmt.Errorf("no model configured; set \"model\" in config.json")
	}
	return providerName, model, nil
}

type fetchedProviderModel struct {
	ID               string   `json:"id"`
	ContextWindow    int      `json:"context_window,omitempty"`
	Reasoning        *bool    `json:"reasoning,omitempty"`
	ReasoningOptions []string `json:"reasoning_options,omitempty"`
	ReasoningToggle  *bool    `json:"reasoning_toggle,omitempty"`
}

func fetchProviderModels(ctx context.Context, providerName string, p config.Provider) []string {
	models, _ := fetchProviderModelsWithError(ctx, providerName, p)
	return models
}

func fetchProviderModelsWithError(ctx context.Context, providerName string, p config.Provider) ([]string, error) {
	infos, err := fetchProviderModelDetailsWithError(ctx, providerName, p)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(infos))
	for _, m := range infos {
		if id := strings.TrimSpace(m.ID); id != "" {
			out = append(out, id)
		}
	}
	return out, nil
}

func fetchProviderModelDetails(ctx context.Context, providerName string, p config.Provider) []fetchedProviderModel {
	models, _ := fetchProviderModelDetailsWithError(ctx, providerName, p)
	return models
}

func fetchProviderModelDetailsWithError(ctx context.Context, providerName string, p config.Provider) ([]fetchedProviderModel, error) {
	providerType := strings.ToLower(strings.TrimSpace(p.Type))
	if providerType == "" {
		providerType = strings.ToLower(strings.TrimSpace(providerName))
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		switch providerType {
		case "openai":
			p.BaseURL = "https://api.openai.com/v1"
		case "openrouter":
			p.BaseURL = "https://openrouter.ai/api/v1"
		case "anthropic":
			p.BaseURL = "https://api.anthropic.com/v1"
		case "ollama":
			p.BaseURL = "http://localhost:11434/v1"
		}
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		return nil, fmt.Errorf("provider %q has no base URL", providerName)
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if strings.HasSuffix(base, "/v1") {
		base += "/models"
	} else {
		base += "/v1/models"
	}
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		},
	}
	req, err := http.NewRequestWithContext(c, http.MethodGet, base, nil)
	if err != nil {
		return nil, fmt.Errorf("build models request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if providerType == "anthropic" {
		if p.APIKey != "" {
			req.Header.Set("x-api-key", p.APIKey)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch models: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}
	out := make([]fetchedProviderModel, 0, len(body.Data))
	for _, raw := range body.Data {
		id := strings.TrimSpace(stringValue(raw["id"]))
		if id == "" {
			id = strings.TrimSpace(stringValue(raw["name"]))
		}
		if id == "" {
			continue
		}
		reasoning, options, toggle, hasReasoning := extractReasoningMetadata(raw)
		model := fetchedProviderModel{
			ID:               id,
			ContextWindow:    extractContextWindow(raw),
			ReasoningOptions: normalizeReasoningOptions(options),
		}
		if hasReasoning {
			model.Reasoning = reasoning
			model.ReasoningToggle = toggle
		}
		if len(model.ReasoningOptions) > 0 && model.Reasoning == nil {
			v := true
			model.Reasoning = &v
		}
		out = append(out, model)
	}
	return out, nil
}

func extractReasoningMetadata(entry map[string]any) (reasoning *bool, options []string, toggle *bool, present bool) {
	if entry == nil {
		return nil, nil, nil, false
	}
	maps := []map[string]any{entry}
	for _, nestedKey := range []string{"capabilities", "metadata", "model_info", "architecture"} {
		if nested, ok := entry[nestedKey].(map[string]any); ok {
			maps = append(maps, nested)
		}
	}
	for _, candidate := range maps {
		if reasoning == nil {
			for _, key := range []string{"reasoning", "supports_reasoning"} {
				if v, ok := candidate[key].(bool); ok {
					copied := v
					reasoning = &copied
					present = true
					break
				}
			}
		}
		if toggle == nil {
			for _, key := range []string{"reasoning_toggle", "supports_reasoning_toggle", "reasoning_switch"} {
				if v, ok := candidate[key].(bool); ok {
					copied := v
					toggle = &copied
					present = true
					break
				}
			}
		}
		if len(options) == 0 {
			for _, key := range []string{"reasoning_options", "supported_reasoning_levels", "reasoning_levels", "thinking_levels"} {
				raw, ok := candidate[key]
				if !ok {
					continue
				}
				parsed := stringListValue(raw)
				if len(parsed) > 0 {
					options = parsed
					present = true
					break
				}
			}
		}
	}
	return reasoning, options, toggle, present
}

func stringListValue(v any) []string {
	switch values := v.(type) {
	case []any:
		out := make([]string, 0, len(values))
		for _, item := range values {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(values))
		for _, s := range values {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		var out []string
		for _, part := range strings.Split(values, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	default:
		return nil
	}
}

func applyDetectedContextWindows(cfg *config.Config, models []fetchedProviderModel) {
	if cfg == nil || len(models) == 0 {
		return
	}
	for _, m := range models {
		if strings.TrimSpace(m.ID) == "" || m.ContextWindow <= 0 {
			continue
		}
		if cfg.DetectedContextWindows == nil {
			cfg.DetectedContextWindows = make(map[string]int)
		}
		cfg.DetectedContextWindows[m.ID] = m.ContextWindow
	}
}

func extractContextWindow(entry map[string]any) int {
	if entry == nil {
		return 0
	}
	keys := []string{
		"context_window", "context_length", "max_context_length",
		"max_context_tokens", "max_model_len", "max_input_tokens",
		"input_token_limit", "context_size", "n_ctx",
	}
	for _, key := range keys {
		if v := positiveContextInt(entry[key]); v > 0 {
			return v
		}
	}
	for _, nestedKey := range []string{"top_provider", "limits", "capabilities", "metadata", "model_info", "architecture"} {
		if nested, ok := entry[nestedKey].(map[string]any); ok {
			if v := extractContextWindow(nested); v > 0 {
				return v
			}
		}
	}
	return 0
}

func positiveContextInt(v any) int {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int(x)
		}
	case int:
		if x > 0 {
			return x
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return int(n)
		}
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		if s == "" {
			return 0
		}
		s = strings.NewReplacer(",", "", "_", "", " ", "").Replace(s)
		mult := 1.0
		if strings.HasSuffix(s, "k") {
			mult = 1_000
			s = strings.TrimSuffix(s, "k")
		} else if strings.HasSuffix(s, "m") {
			mult = 1_000_000
			s = strings.TrimSuffix(s, "m")
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 {
			return int(f * mult)
		}
	}
	return 0
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func buildModelOptions(cfg config.Config, activeProvider, activeModel string) []tui.ModelOption {
	return buildModelOptionsWithFetched(cfg, activeProvider, activeModel, nil)
}

func buildModelOptionsWithFetched(cfg config.Config, activeProvider, activeModel string, fetched []string) []tui.ModelOption {
	catalogs := make(map[string][]fetchedProviderModel)
	if len(fetched) > 0 {
		models := make([]fetchedProviderModel, 0, len(fetched))
		for _, id := range fetched {
			models = append(models, fetchedProviderModel{ID: id})
		}
		provider := strings.TrimSpace(activeProvider)
		catalogs[provider] = models
	}
	return buildModelOptionsFromCatalogs(cfg, activeProvider, activeModel, catalogs)
}

func buildHeadlessPrompt(instruction string, stdin io.Reader, stdinTTY bool) (string, error) {
	instruction = strings.TrimSpace(instruction)
	var piped string
	if !stdinTTY && stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		piped = strings.TrimSpace(string(data))
	}

	switch {
	case instruction != "" && piped != "":
		return instruction + "\n\n" + headlessStdinBannerStart + "\n" + piped, nil
	case instruction != "":
		return instruction, nil
	case piped != "":
		return piped, nil
	default:
		return "", fmt.Errorf("no prompt provided; use -p \"instruction\" or pipe input on stdin")
	}
}

func generateSessionID(now time.Time) string {
	seq := cliSessionSeq.Add(1)
	var suffix string
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err == nil {
		suffix = hex.EncodeToString(buf)
	}
	if suffix == "" {
		suffix = fmt.Sprintf("%06x", seq)
	}
	return fmt.Sprintf("sess-%s-%s-%d", now.UTC().Format("20060102-150405"), suffix, seq)
}

func deriveSessionTitle(promptText string) string {
	for _, line := range strings.Split(promptText, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		title := strings.Join(fields, " ")
		runes := []rune(title)
		if len(runes) > sessionIDTitleMaxRunes {
			title = string(runes[:sessionIDTitleMaxRunes-1]) + "…"
		}
		if title != "" {
			return title
		}
	}
	return "New session"
}

func resolveSession(store *db.Store, opts cliOptions, headless bool, promptText string) (db.Session, bool, error) {
	if id := strings.TrimSpace(opts.sessionID); id != "" {
		sess, err := store.GetSession(id)
		if err != nil {
			return db.Session{}, false, fmt.Errorf("session %q not found or unreadable: %w", id, err)
		}
		return sess, true, nil
	}
	if opts.continueSession {
		sessions, err := store.ListSessions()
		if err != nil {
			return db.Session{}, false, fmt.Errorf("list sessions: %w", err)
		}
		if len(sessions) > 0 {
			return sessions[0], true, nil
		}
	}

	id := generateSessionID(time.Now())
	title := "New session"
	if headless {
		title = deriveSessionTitle(promptText)
	}
	if err := store.CreateSession(id, title); err != nil {
		return db.Session{}, false, fmt.Errorf("create session: %w", err)
	}
	return db.Session{ID: id, Title: title}, false, nil
}

func loadSessionState(store *db.Store, sessionID string) ([]provider.Message, []string, int64, []string, error) {
	restored, err := agent.LoadSessionHistory(store, sessionID)
	if err != nil {
		return nil, nil, 0, nil, err
	}
	return restored.History, restored.Pins, restored.NextTurn, restored.Warnings, nil
}

type headlessJSONDiagnostic struct {
	Type               string `json:"type"`
	Kind               string `json:"kind,omitempty"`
	Summary            string `json:"summary,omitempty"`
	IsError            bool   `json:"is_error,omitempty"`
	Error              string `json:"error,omitempty"`
	RequestID          string `json:"request_id,omitempty"`
	Generation         uint64 `json:"generation,omitempty"`
	Attempt            int    `json:"attempt,omitempty"`
	EstimatedTokens    int    `json:"estimated_tokens,omitempty"`
	ActualTokens       int    `json:"actual_tokens,omitempty"`
	TruncationReason   string `json:"truncation_reason,omitempty"`
	ApprovalSource     string `json:"approval_source,omitempty"`
	ProviderErrorClass string `json:"provider_error_class,omitempty"`
	DurationMS         int64  `json:"duration_ms,omitempty"`
}

type headlessJSONResult struct {
	SessionID      string                    `json:"session_id"`
	Model          string                    `json:"model"`
	PermissionMode string                    `json:"permission_mode"`
	Status         string                    `json:"status"`
	FinalText      string                    `json:"final_text"`
	Error          string                    `json:"error,omitempty"`
	Canceled       bool                      `json:"canceled,omitempty"`
	Usage          provider.Usage            `json:"usage"`
	Verification   *agent.VerificationReport `json:"verification,omitempty"`
	Diagnostics    []headlessJSONDiagnostic  `json:"diagnostics,omitempty"`
}

func runHeadless(ctx context.Context, ag *agent.Agent, promptText string, stdout, stderr io.Writer, jsonOutput bool) int {
	if strings.TrimSpace(promptText) == "" {
		fmt.Fprintln(stderr, "apollo: no prompt provided; use -p \"instruction\" or pipe input on stdin")
		return 1
	}
	var diagnostics []headlessJSONDiagnostic
	onEvent := func(ev agent.Event) {
		if !jsonOutput {
			return
		}
		if ev.Type == agent.EventDiagnostic || ev.Type == agent.EventVerify {
			d := headlessJSONDiagnostic{
				Type:               string(ev.Type),
				Kind:               ev.Kind,
				Summary:            ev.Summary,
				IsError:            ev.IsError,
				RequestID:          ev.RequestID,
				Generation:         ev.Generation,
				Attempt:            ev.Attempt,
				EstimatedTokens:    ev.EstimatedTokens,
				ActualTokens:       ev.ActualTokens,
				TruncationReason:   ev.TruncationReason,
				ApprovalSource:     ev.ApprovalSource,
				ProviderErrorClass: ev.ProviderErrorClass,
				DurationMS:         ev.Duration.Milliseconds(),
			}
			if ev.Err != nil {
				d.Error = ev.Err.Error()
			}
			diagnostics = append(diagnostics, d)
		}
	}
	finalText, err := ag.Run(ctx, promptText, onEvent)

	exitCode := 0
	status := "ok"
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			exitCode = 130
			status = "canceled"
		} else {
			exitCode = 1
			var verifyErr *agent.VerificationError
			if errors.As(err, &verifyErr) {
				status = "verification_failed"
			} else {
				status = "error"
			}
		}
	}
	if jsonOutput {
		result := headlessJSONResult{
			SessionID:      ag.SessionID(),
			Model:          ag.ActiveModel(),
			PermissionMode: string(ag.PermissionMode()),
			Status:         status,
			FinalText:      strings.TrimRight(finalText, "\n"),
			Usage:          ag.UsageTotals(),
			Diagnostics:    diagnostics,
		}
		if report, ok := ag.LastVerification(); ok {
			copied := report
			result.Verification = &copied
		}
		if err != nil {
			result.Error = err.Error()
			result.Canceled = ctx.Err() != nil || errors.Is(err, context.Canceled)
		}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if encErr := enc.Encode(result); encErr != nil {
			fmt.Fprintf(stderr, "apollo: encode JSON result: %v\n", encErr)
			return 1
		}
		return exitCode
	}
	if err != nil {
		if exitCode == 130 {
			fmt.Fprintln(stderr, "apollo: canceled")
		} else {
			fmt.Fprintf(stderr, "apollo: %v\n", err)
		}
		return exitCode
	}
	if strings.TrimSpace(finalText) != "" {
		fmt.Fprintln(stdout, strings.TrimRight(finalText, "\n"))
	}
	return 0
}

func runTUI(
	ctx context.Context,
	options tui.Options,
	sess db.Session,
	resumed bool,
	stderr io.Writer,
) int {
	model := tui.NewModel(options)
	if resumed {
		if err := model.LoadSession(sess.ID); err != nil {
			fmt.Fprintf(stderr, "apollo: load session %s: %v\n", sess.ID, err)
			return 1
		}
	}
	if err := tui.Run(ctx, model); err != nil {
		if errors.Is(err, tui.ErrShutdownTimeout) || ctx.Err() == nil {
			fmt.Fprintf(stderr, "apollo: %v\n", err)
		}
		if ctx.Err() != nil {
			return 130
		}
		return 1
	}
	if ctx.Err() != nil {
		return 130
	}
	return 0
}

// cliApprovalFunc implements interactive [y/N] approval for headless mode.
// When no controlling terminal is available (for example piped non-interactive
// execution), risky actions are denied safely.
func cliApprovalFunc(stderr io.Writer) tools.ApprovalFunc {
	return func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
		summary := strings.TrimSpace(req.Summary)
		if summary == "" {
			summary = fmt.Sprintf("Allow %s on %s?", req.ToolName, req.Path)
		}
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintf(stderr, "apollo: approval required but no interactive terminal is available: %s\n", summary)
			return false, nil
		}
		defer tty.Close()

		if p := strings.TrimSpace(req.Preview); p != "" {
			fmt.Fprintf(tty, "\n%s\n", p)
		}
		if d := strings.TrimSpace(req.Diff); d != "" {
			fmt.Fprintf(tty, "\n%s\n", d)
		}
		fmt.Fprintf(tty, "\n%s [y/N]: ", summary)
		type result struct {
			line string
			err  error
		}
		ch := make(chan result, 1)
		go func() {
			line, readErr := bufio.NewReader(tty).ReadString('\n')
			ch <- result{line: line, err: readErr}
		}()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case res := <-ch:
			if res.err != nil && strings.TrimSpace(res.line) == "" {
				return false, nil
			}
			answer := strings.ToLower(strings.TrimSpace(res.line))
			return answer == "y" || answer == "yes", nil
		}
	}
}

// providerCompactionCompleter uses the active provider one-shot streaming call
// to generate the structured 5-section compaction summary.
type providerCompactionCompleter struct {
	router       *provider.Router
	prov         provider.Provider
	defaultModel string
}

func (c providerCompactionCompleter) CompleteCompaction(ctx context.Context, model, systemPrompt, transcript string) (string, error) {
	if c.router != nil {
		prov, ref, err := c.router.Resolve(provider.ModelRef{Model: model})
		if err != nil {
			return "", err
		}
		return collectCompletion(ctx, prov, provider.ChatRequest{Purpose: "compaction", Model: ref.Model, SystemPrefix: systemPrompt, Messages: []provider.Message{{Role: provider.RoleUser, Content: transcript}}, ThinkingLevel: provider.ThinkingNone})
	}
	if strings.TrimSpace(model) == "" {
		model = c.defaultModel
	}
	return collectCompletion(ctx, c.prov, provider.ChatRequest{
		Model:         model,
		SystemPrefix:  systemPrompt,
		Messages:      []provider.Message{{Role: provider.RoleUser, Content: transcript}},
		ThinkingLevel: provider.ThinkingNone,
	})
}

// providerSubagentRunner executes one isolated sub-agent model turn using the
// active provider and the requested subagent/default model.
type providerSubagentRunner struct {
	cfg          config.Config
	router       *provider.Router
	prov         provider.Provider
	defaultModel string
}

func (r *providerSubagentRunner) RunTurn(ctx context.Context, req tools.SubagentTurnRequest) (tools.SubagentTurnResponse, error) {
	model := strings.TrimSpace(req.Model)
	prov := r.prov
	if r.router != nil {
		p, ref, err := r.router.Resolve(provider.ModelRef{Provider: req.Provider, Model: model})
		if err != nil {
			return tools.SubagentTurnResponse{}, err
		}
		prov, model = p, ref.Model
	}
	if model == "" {
		model = r.defaultModel
	}
	if prov == nil {
		return tools.SubagentTurnResponse{}, fmt.Errorf("provider is not configured")
	}
	request := provider.ChatRequest{
		Purpose:         "subagent",
		Model:           model,
		SystemPrefix:    req.SystemPrompt,
		Messages:        req.Messages,
		Tools:           req.Tools,
		ThinkingLevel:   provider.ThinkingNone,
		MaxTokens:       r.cfg.EffectiveMaxOutputTokens(model, 8192),
		ThinkingProfile: r.cfg.ModelThinkingProfile(model),
	}
	if estimate := provider.EstimateRequestTokens(request) + request.MaxTokens; estimate > r.cfg.EffectiveContextWindow(model, 0) {
		return tools.SubagentTurnResponse{}, fmt.Errorf("sub-agent context window exceeded: %d tokens", estimate)
	}
	stream, err := prov.ChatStream(ctx, request)
	if err != nil {
		return tools.SubagentTurnResponse{}, err
	}
	var text strings.Builder
	var calls []provider.ToolCall
	var usage provider.Usage
	for ev := range stream {
		if ctx != nil && ctx.Err() != nil {
			return tools.SubagentTurnResponse{}, ctx.Err()
		}
		switch ev.Type {
		case provider.EventUsage:
			if ev.Usage != nil {
				usage = *ev.Usage
			}
		case provider.EventTextDelta:
			text.WriteString(ev.Delta)
		case provider.EventToolCall:
			if ev.ToolCall != nil {
				calls = append(calls, *ev.ToolCall)
			}
		case provider.EventError:
			if ev.Err != nil {
				return tools.SubagentTurnResponse{}, ev.Err
			}
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return tools.SubagentTurnResponse{}, ctx.Err()
	}
	return tools.SubagentTurnResponse{
		Usage:     usage,
		Text:      text.String(),
		ToolCalls: calls,
	}, nil
}

func collectCompletion(ctx context.Context, prov provider.Provider, req provider.ChatRequest) (string, error) {
	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx != nil && ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			out.WriteString(ev.Delta)
		case provider.EventError:
			if ev.Err != nil {
				return out.String(), ev.Err
			}
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}
