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
	"sort"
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
	defaultMaxContextTokens  = 128000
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
	showVersion     bool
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
	fs.BoolVar(&opts.showVersion, "version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if strings.TrimSpace(opts.prompt) == "" && fs.NArg() > 0 {
		opts.prompt = strings.Join(fs.Args(), " ")
	}
	if opts.continueSession && strings.TrimSpace(opts.sessionID) != "" {
		return opts, fmt.Errorf("--continue and --session cannot be used together")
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
	storePath := filepath.Join(globalDir, "sessions.db")
	store, err := db.Open(storePath)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: open session store: %v\n", err)
		return 1
	}
	defer store.Close()
	_ = os.Chmod(storePath, 0600)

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
		mcpServers = append(mcpServers, mcp.ServerConfig{Name: name, Transport: mcp.Transport(s.Type), Command: s.Command, Args: s.Args, Env: s.Env, Dir: s.Dir, URL: s.URL, Headers: s.Headers, TimeoutSec: s.TimeoutSec, Disabled: s.Disabled, MaxDescLen: s.MaxDescLen})
	}
	mcpClient := mcp.NewClient(mcpServers, nil)
	defer mcpClient.Close()
	runner := &providerSubagentRunner{prov: prov, defaultModel: model}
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

	skills, err := prompt.DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: discover skills: %v\n", err)
		return 1
	}
	sysPrompt, err := prompt.Build(prompt.BuildOptions{
		ProjectRoot:     projectRoot,
		GlobalConfigDir: globalDir,
		Skills:          skills,
	})
	if err != nil {
		fmt.Fprintf(stderr, "apollo: build system prompt: %v\n", err)
		return 1
	}

	contextManager := agent.NewContextManager(agent.ContextConfig{
		MaxContextTokens: defaultMaxContextTokens,
		CompactModel:     cfg.CompactModel,
		DefaultModel:     model,
		Completer: providerCompactionCompleter{
			prov:         prov,
			defaultModel: model,
		},
	})
	queue := agent.NewPromptQueue()

	ag := agent.New(agent.Config{
		Provider:         prov,
		Registry:         registry,
		Boundary:         boundary,
		Locks:            locks,
		Queue:            queue,
		ContextManager:   contextManager,
		Store:            store,
		SessionID:        sess.ID,
		ActiveModel:      model,
		MaxContextTokens: defaultMaxContextTokens,
		AppConfig:        cfg,
		PermissionMode:   tools.ModeNormal,
		SystemPrefix:     sysPrompt.CacheablePrefix,
		SystemSuffix:     sysPrompt.DynamicSuffix,
		ThinkingLevel:    provider.ThinkingNone,
	})

	var pins []string
	if resumed {
		history, loadedPins, nextTurn, loadErr := loadSessionState(store, sess.ID)
		if loadErr != nil {
			fmt.Fprintf(stderr, "apollo: load session %s: %v\n", sess.ID, loadErr)
			return 1
		}
		ag.RestoreSession(sess.ID, history, loadedPins, nextTurn)
		pins = loadedPins
	} else {
		ag.NewSession(sess.ID)
		ag.SetPins(nil)
	}

	if headless {
		ag.SetApprovalFunc(cliApprovalFunc(stderr))
		return runHeadless(ctx, ag, promptText, stdout, stderr)
	}

	return runTUI(ctx, tui.Options{
		Agent:            ag,
		Queue:            queue,
		Store:            store,
		Config:           cfg,
		MCPClient:        mcpClient,
		ProjectRoot:      projectRoot,
		GlobalConfigDir:  globalDir,
		SessionID:        sess.ID,
		SessionTitle:     sess.Title,
		ActiveProvider:   providerName,
		ActiveModel:      model,
		Models:           buildModelOptionsWithFetched(cfg, providerName, model, fetchProviderModels(ctx, providerName, cfg.Providers[providerName])),
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: defaultMaxContextTokens,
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

func fetchProviderModels(ctx context.Context, providerName string, p config.Provider) []string {
	if strings.TrimSpace(p.BaseURL) == "" {
		providerType := strings.ToLower(strings.TrimSpace(p.Type))
		if providerType == "" {
			providerType = strings.ToLower(strings.TrimSpace(providerName))
		}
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
		return nil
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
		return nil
	}
	req.Header.Set("Accept", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&body) != nil {
		return nil
	}
	out := make([]string, 0, len(body.Data))
	for _, m := range body.Data {
		if strings.TrimSpace(m.ID) != "" {
			out = append(out, m.ID)
		}
	}
	return out
}

func buildModelOptions(cfg config.Config, activeProvider, activeModel string) []tui.ModelOption {
	return buildModelOptionsWithFetched(cfg, activeProvider, activeModel, nil)
}

func buildModelOptionsWithFetched(cfg config.Config, activeProvider, activeModel string, fetched []string) []tui.ModelOption {
	modelSet := make(map[string]bool)
	var models []string
	addModel := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" || modelSet[m] {
			return
		}
		modelSet[m] = true
		models = append(models, m)
	}
	if len(fetched) > 0 {
		for _, name := range fetched {
			addModel(name)
		}
	} else {
		for name := range cfg.Models {
			addModel(name)
		}
	}
	addModel(activeModel)
	sort.Strings(models)

	providerSet := make(map[string]bool)
	var providers []string
	addProvider := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || providerSet[p] {
			return
		}
		providerSet[p] = true
		providers = append(providers, p)
	}
	addProvider(activeProvider)
	for name := range cfg.Providers {
		addProvider(name)
	}
	sort.Strings(providers)

	seen := make(map[string]bool)
	options := make([]tui.ModelOption, 0, len(providers)*len(models))
	for _, prov := range providers {
		for _, m := range models {
			key := prov + "\x00" + m
			if seen[key] {
				continue
			}
			seen[key] = true
			options = append(options, tui.ModelOption{
				Provider: prov,
				Model:    m,
				Label:    m,
			})
		}
	}
	return options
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

func loadSessionState(store *db.Store, sessionID string) ([]provider.Message, []string, int64, error) {
	records, err := store.Messages(sessionID)
	if err != nil {
		return nil, nil, 0, err
	}
	history := make([]provider.Message, 0, len(records))
	var maxTurn int64
	for _, rec := range records {
		if rec.Turn > maxTurn {
			maxTurn = rec.Turn
		}
		switch provider.Role(rec.Role) {
		case provider.RoleUser:
			history = append(history, provider.Message{Role: provider.RoleUser, Content: rec.Content})
		case provider.RoleAssistant:
			history = append(history, provider.Message{Role: provider.RoleAssistant, Content: rec.Content})
		}
	}
	pinRecords, err := store.Pins(sessionID)
	if err != nil {
		return nil, nil, 0, err
	}
	pins := make([]string, 0, len(pinRecords))
	for _, p := range pinRecords {
		if text := strings.TrimSpace(p.Content); text != "" {
			pins = append(pins, text)
		}
	}
	return history, pins, maxTurn, nil
}

func runHeadless(ctx context.Context, ag *agent.Agent, promptText string, stdout, stderr io.Writer) int {
	if strings.TrimSpace(promptText) == "" {
		fmt.Fprintln(stderr, "apollo: no prompt provided; use -p \"instruction\" or pipe input on stdin")
		return 1
	}
	finalText, err := ag.Run(ctx, promptText, nil)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			fmt.Fprintln(stderr, "apollo: canceled")
			return 130
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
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
		if ctx.Err() != nil {
			return 130
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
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
	prov         provider.Provider
	defaultModel string
}

func (c providerCompactionCompleter) CompleteCompaction(ctx context.Context, model, systemPrompt, transcript string) (string, error) {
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
	prov         provider.Provider
	defaultModel string
}

func (r *providerSubagentRunner) RunTurn(ctx context.Context, req tools.SubagentTurnRequest) (tools.SubagentTurnResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = r.defaultModel
	}
	if r.prov == nil {
		return tools.SubagentTurnResponse{}, fmt.Errorf("provider is not configured")
	}
	stream, err := r.prov.ChatStream(ctx, provider.ChatRequest{
		Model:         model,
		SystemPrefix:  req.SystemPrompt,
		Messages:      req.Messages,
		Tools:         req.Tools,
		ThinkingLevel: provider.ThinkingNone,
	})
	if err != nil {
		return tools.SubagentTurnResponse{}, err
	}
	var text strings.Builder
	var calls []provider.ToolCall
	for ev := range stream {
		if ctx != nil && ctx.Err() != nil {
			return tools.SubagentTurnResponse{}, ctx.Err()
		}
		switch ev.Type {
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
