package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type Config struct {
	Provider         provider.Provider
	Registry         *tools.Registry
	Boundary         *tools.Boundary
	Locks            *tools.FileLockMap
	Queue            *PromptQueue
	ContextManager   *ContextManager
	Store            *db.Store
	SessionID        string
	ActiveModel      string
	MaxContextTokens int
	AppConfig        config.Config
	PermissionMode   tools.PermissionMode
	Approve          tools.ApprovalFunc
	SystemPrefix     string
	SystemSuffix     string
	ThinkingLevel    provider.ThinkingLevel
	MaxTokens        int

	// Runtime safety limits. Zero values select safe defaults (or unlimited
	// for budgets/timeouts).
	MaxIterations  int
	MaxToolCalls   int
	TokenBudget    int
	RunTimeout     time.Duration
	VerifyCommands []string
}

type EventType string

const (
	EventTextDelta     EventType = "text_delta"
	EventThinkingDelta EventType = "thinking_delta"
	EventThinkingDone  EventType = "thinking_done"
	EventToolStart     EventType = "tool_start"
	EventToolEnd       EventType = "tool_end"
	EventUsage         EventType = "usage"
	EventCompact       EventType = "compact"
	EventCanceled      EventType = "canceled"
	EventError         EventType = "error"
	EventDiagnostic    EventType = "diagnostic"
	EventVerify        EventType = "verify"
)

type Event struct {
	Type     EventType
	Delta    string
	Thinking *provider.ThinkingBlock
	ToolCall *provider.ToolCall
	Result   *tools.ExecResult
	Usage    *provider.Usage
	Summary  string
	Output   string
	IsError  bool
	Kind     string
	Err      error
}

type Agent struct {
	cfg            Config
	permissionMode tools.PermissionMode
	systemPrefix   string
	systemSuffix   string
	pins           []string
	messages       []provider.Message
	tokenCounter   provider.HybridTokenCounter
	turnCounter    int64
	lastPersistID  int64
	mu             sync.Mutex
}

func New(cfg Config) *Agent {
	mode := cfg.PermissionMode
	if mode == "" {
		mode = tools.ModeNormal
	}
	if cfg.Queue == nil {
		cfg.Queue = NewPromptQueue()
	}
	if cfg.ContextManager == nil {
		cfg.ContextManager = NewContextManager(ContextConfig{
			MaxContextTokens: cfg.MaxContextTokens,
			CompactModel:     cfg.AppConfig.CompactModel,
			DefaultModel:     cfg.ActiveModel,
		})
	}
	// Initialize inherited sub-agent context from the parent configuration so
	// children share harness/instruction authority and model/limit settings
	// even before any reload or model switch occurs.
	if reg := cfg.Registry; reg != nil {
		reg.SetSubagentPrompt(cfg.SystemPrefix, cfg.SystemSuffix)
		reg.SetSubagentModels(cfg.ActiveModel, cfg.AppConfig.SubagentModel)
		maxIter := cfg.MaxIterations
		if maxIter <= 0 {
			maxIter = cfg.AppConfig.MaxIterations
		}
		if maxIter > 0 {
			reg.SetSubagentMaxIterations(maxIter)
		}
	}
	return &Agent{
		cfg:            cfg,
		permissionMode: mode,
		systemPrefix:   cfg.SystemPrefix,
		systemSuffix:   cfg.SystemSuffix,
	}
}

func (a *Agent) SetPermissionMode(mode tools.PermissionMode) {
	if mode == "" {
		return
	}
	a.mu.Lock()
	a.permissionMode = mode
	a.mu.Unlock()
}

func (a *Agent) currentPermissionMode() tools.PermissionMode {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.permissionMode != "" {
		return a.permissionMode
	}
	return tools.ModeNormal
}

func (a *Agent) SetSystemPrompt(prefix, suffix string) {
	a.mu.Lock()
	a.systemPrefix = prefix
	a.systemSuffix = suffix
	reg := a.cfg.Registry
	a.mu.Unlock()
	if reg != nil {
		reg.SetSubagentPrompt(prefix, suffix)
	}
}

// UpdateSystemPrompt swaps the system prompt after instruction reload and keeps
// sub-agent inheritance in sync.
func (a *Agent) UpdateSystemPrompt(prefix, suffix string) {
	a.SetSystemPrompt(prefix, suffix)
}

func (a *Agent) SetModel(model string) {
	model = strings.TrimSpace(model)
	a.mu.Lock()
	a.cfg.ActiveModel = model
	reg := a.cfg.Registry
	cfg := a.cfg.AppConfig
	a.mu.Unlock()
	if reg != nil {
		reg.SetSubagentModels(model, cfg.SubagentModel)
	}
}

// SetDetectedContextWindows replaces runtime-only context-window metadata
// discovered from providers. The map is copied so callers cannot mutate agent
// state concurrently.
func (a *Agent) SetDetectedContextWindows(windows map[string]int) {
	copied := make(map[string]int, len(windows))
	for name, limit := range windows {
		if strings.TrimSpace(name) != "" && limit > 0 {
			copied[strings.TrimSpace(name)] = limit
		}
	}
	a.mu.Lock()
	a.cfg.AppConfig.DetectedContextWindows = copied
	a.mu.Unlock()
}

// EffectiveMaxContextTokens returns the context window limit for the active
// (or supplied) model using per-model configuration with fallback.
func (a *Agent) EffectiveMaxContextTokens(model string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(model) == "" {
		model = a.cfg.ActiveModel
	}
	limit := a.cfg.AppConfig.EffectiveContextWindow(model, a.cfg.MaxContextTokens)
	if limit <= 0 {
		limit = a.cfg.MaxContextTokens
	}
	if limit <= 0 {
		limit = 128000
	}
	return limit
}

// SetThinkingLevel updates the reasoning/thinking level for subsequent turns.
// An empty level normalizes to ThinkingNone.
func (a *Agent) SetThinkingLevel(level provider.ThinkingLevel) {
	if level == "" {
		level = provider.ThinkingNone
	}
	a.mu.Lock()
	a.cfg.ThinkingLevel = level
	a.mu.Unlock()
}

// SetProvider swaps the active provider adapter for subsequent turns without
// clearing conversation history. A nil provider is ignored so a failed
// provider switch can never leave the agent without an adapter.
func (a *Agent) SetProvider(p provider.Provider) {
	if p == nil {
		return
	}
	a.mu.Lock()
	a.cfg.Provider = p
	a.mu.Unlock()
}

// SetApprovalFunc installs the approval handler passed to tool sessions.
// A nil handler keeps the default-deny safety behavior.
func (a *Agent) SetApprovalFunc(fn tools.ApprovalFunc) {
	a.mu.Lock()
	a.cfg.Approve = fn
	a.mu.Unlock()
}

func (a *Agent) SetPins(pins []string) {
	a.mu.Lock()
	a.pins = append([]string(nil), pins...)
	a.mu.Unlock()
}

// Pins returns a snapshot of the current pinned session notes.
func (a *Agent) Pins() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.pins...)
}

// SessionID returns the SQLite session ID currently bound to the agent.
func (a *Agent) SessionID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.SessionID
}

// ActiveModel returns the model ID currently selected for subsequent turns.
func (a *Agent) ActiveModel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.ActiveModel
}

// PermissionMode returns the active tool permission mode.
func (a *Agent) PermissionMode() tools.PermissionMode {
	return a.currentPermissionMode()
}

// NewSession resets conversation history, counters, and pins and binds the
// agent to sessionID for subsequent persistence.
func (a *Agent) NewSession(sessionID string) {
	a.mu.Lock()
	a.cfg.SessionID = strings.TrimSpace(sessionID)
	a.messages = nil
	a.pins = nil
	a.turnCounter = 0
	a.tokenCounter = provider.HybridTokenCounter{}
	a.mu.Unlock()
}

// RestoreSession replaces the agent's in-memory conversation with persisted
// history, binds it to sessionID, restores pinned notes, and resumes turn
// numbering after nextTurn.
func (a *Agent) RestoreSession(sessionID string, messages []provider.Message, pins []string, nextTurn int64) {
	a.mu.Lock()
	a.cfg.SessionID = strings.TrimSpace(sessionID)
	a.messages = cloneMessageSlice(messages)
	a.pins = append([]string(nil), pins...)
	a.turnCounter = nextTurn
	a.tokenCounter = provider.HybridTokenCounter{}
	a.mu.Unlock()
}

// ContextUsed reports the latest context-window token estimate tracked by the
// agent (ground-truth usage when available, otherwise local estimation).
func (a *Agent) ContextUsed() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tokenCounter.LastContextUsed
}

// UsageTotals returns aggregate token usage recorded across the current
// session by the agent's hybrid token counter.
func (a *Agent) UsageTotals() provider.Usage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return provider.Usage{
		InputTokens:      a.tokenCounter.TotalInput,
		OutputTokens:     a.tokenCounter.TotalOutput,
		ReasoningTokens:  a.tokenCounter.TotalReasoning,
		CacheReadTokens:  a.tokenCounter.TotalCacheRead,
		CacheWriteTokens: a.tokenCounter.TotalCacheWrite,
	}
}

// Complete performs a one-shot completion with the active provider and model,
// returning the concatenated assistant text. It is used by commands such as
// /init that need a single non-conversational LLM call.
func (a *Agent) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	prov := a.cfg.Provider
	model := a.cfg.ActiveModel
	thinkLvl := a.cfg.ThinkingLevel
	maxTok := a.cfg.MaxTokens
	prof := a.cfg.AppConfig.Models[model]
	a.mu.Unlock()

	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	req := provider.ChatRequest{
		Model:           model,
		SystemPrefix:    systemPrompt,
		Messages:        []provider.Message{{Role: provider.RoleUser, Content: userPrompt}},
		ThinkingLevel:   thinkLvl,
		ThinkingProfile: prof,
		MaxTokens:       maxTok,
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx.Err() != nil {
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
	if ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}

func (a *Agent) Messages() []provider.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]provider.Message, len(a.messages))
	for i, m := range a.messages {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			cp.ToolResults = append([]provider.ToolResult(nil), m.ToolResults...)
		}
		out[i] = cp
	}
	return out
}

func (a *Agent) buildSessionContext(turn int64) *tools.SessionContext {
	a.mu.Lock()
	approve := a.cfg.Approve
	a.mu.Unlock()
	return tools.NewSessionContext(
		a.cfg.SessionID,
		turn,
		a.currentPermissionMode(),
		approve,
		a.cfg.Store,
	)
}

func formatSuffix(baseSuffix string, pins []string) string {
	base := strings.TrimSpace(baseSuffix)
	if len(pins) == 0 {
		return base
	}
	var b strings.Builder
	if base != "" {
		b.WriteString(base)
		b.WriteString("\n\n")
	}
	b.WriteString("# Pinned Session Context\n")
	for i, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			fmt.Fprintf(&b, "%d. %s\n", i+1, t)
		}
	}
	return strings.TrimSpace(b.String())
}

func (a *Agent) effectiveSuffix() string {
	a.mu.Lock()
	base := a.systemSuffix
	pins := append([]string(nil), a.pins...)
	a.mu.Unlock()
	return formatSuffix(base, pins)
}

func (a *Agent) persistMessage(turn int64, role, content string) error {
	if a.cfg.Store == nil || a.cfg.SessionID == "" {
		return nil
	}
	id, err := a.cfg.Store.AddMessage(a.cfg.SessionID, turn, role, content)
	if err == nil {
		a.mu.Lock()
		if id > a.lastPersistID {
			a.lastPersistID = id
		}
		a.mu.Unlock()
	}
	return err
}

func (a *Agent) persistStructuredMessage(turn int64, msg provider.Message) error {
	if a.cfg.Store == nil || a.cfg.SessionID == "" {
		return nil
	}
	metaBytes, err := json.Marshal(struct {
		Kind    string           `json:"kind"`
		Message provider.Message `json:"message"`
	}{Kind: "provider_message", Message: msg})
	if err != nil {
		return fmt.Errorf("marshal message metadata: %w", err)
	}
	content := msg.Content
	if msg.Role == provider.RoleTool && content == "" {
		var parts []string
		for _, tr := range msg.ToolResults {
			prefix := "ok"
			if tr.IsError {
				prefix = "err"
			}
			parts = append(parts, fmt.Sprintf("[%s:%s] %s", tr.Name, prefix, tr.Content))
		}
		content = strings.Join(parts, "\n")
	}
	id, err := a.cfg.Store.AddStructuredMessage(a.cfg.SessionID, turn, string(msg.Role), content, string(metaBytes))
	if err == nil {
		a.mu.Lock()
		if id > a.lastPersistID {
			a.lastPersistID = id
		}
		a.mu.Unlock()
	}
	return err
}

func (a *Agent) CompactNow(ctx context.Context) (string, error) {
	a.mu.Lock()
	msgs := append([]provider.Message(nil), a.messages...)
	pins := append([]string(nil), a.pins...)
	model := a.cfg.ActiveModel
	sysPrefix := a.systemPrefix
	sysSuffix := a.systemSuffix
	cm := a.cfg.ContextManager
	a.mu.Unlock()

	if cm == nil {
		return "", fmt.Errorf("context manager is not configured")
	}
	compacted, summary, err := cm.Compact(ctx, msgs, pins, model, sysPrefix)
	if err != nil {
		return "", err
	}
	estTokens := provider.EstimateRequestTokens(provider.ChatRequest{
		SystemPrefix: sysPrefix,
		SystemSuffix: formatSuffix(sysSuffix, pins),
		Messages:     compacted,
	})
	a.mu.Lock()
	a.messages = compacted
	a.tokenCounter.LastContextUsed = estTokens
	sessionID := a.cfg.SessionID
	store := a.cfg.Store
	a.mu.Unlock()

	if store != nil && sessionID != "" {
		through, maxErr := store.MaxMessageID(sessionID)
		if maxErr != nil {
			return summary, fmt.Errorf("compaction checkpoint lookup failed: %w", maxErr)
		}
		payload, marshalErr := json.Marshal(compacted)
		if marshalErr != nil {
			return summary, fmt.Errorf("compaction checkpoint encode failed: %w", marshalErr)
		}
		if saveErr := store.SaveCompaction(db.CompactionState{
			SessionID:        sessionID,
			Summary:          summary,
			ThroughMessageID: through,
			MessagesJSON:     string(payload),
		}); saveErr != nil {
			return summary, fmt.Errorf("compaction checkpoint persistence failed: %w", saveErr)
		}
	}
	return summary, nil
}

const (
	maxStreamRetries = 2
	retryBaseDelay   = 250 * time.Millisecond
)

func waitForRetry(ctx context.Context, attempt int) error {
	delay := retryBaseDelay << attempt
	if delay > 2*time.Second {
		delay = 2 * time.Second
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (a *Agent) Run(ctx context.Context, userPrompt string, onEvent func(Event)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	timeout := a.cfg.RunTimeout
	if timeout <= 0 && a.cfg.AppConfig.RunTimeoutSec > 0 {
		timeout = time.Duration(a.cfg.AppConfig.RunTimeoutSec) * time.Second
	}
	a.mu.Unlock()
	runCtx, cancel := context.WithCancel(ctx)
	if timeout > 0 {
		var timeoutCancel context.CancelFunc
		runCtx, timeoutCancel = context.WithTimeout(ctx, timeout)
		defer timeoutCancel()
	}
	defer cancel()

	var emitMu sync.Mutex
	emit := func(ev Event) {
		if onEvent != nil {
			emitMu.Lock()
			onEvent(ev)
			emitMu.Unlock()
		}
	}
	reportPersistenceError := func(err error) {
		if err != nil {
			emit(Event{Type: EventDiagnostic, Kind: "persistence_error", IsError: true, Err: err})
		}
	}
	contextErr := func() error {
		if runCtx.Err() == nil {
			return nil
		}
		if errorsIsCanceled(runCtx.Err()) {
			emit(Event{Type: EventCanceled, Err: context.Canceled})
			return context.Canceled
		}
		emit(Event{Type: EventError, Err: runCtx.Err()})
		return runCtx.Err()
	}

	if err := contextErr(); err != nil {
		return "", err
	}

	a.mu.Lock()
	prov := a.cfg.Provider
	maxIterations := a.cfg.MaxIterations
	if maxIterations <= 0 {
		maxIterations = a.cfg.AppConfig.MaxIterations
	}
	if maxIterations <= 0 {
		maxIterations = 32
	}
	maxToolCalls := a.cfg.MaxToolCalls
	if maxToolCalls <= 0 {
		maxToolCalls = a.cfg.AppConfig.MaxToolCalls
	}
	if maxToolCalls <= 0 {
		maxToolCalls = 128
	}
	tokenBudget := a.cfg.TokenBudget
	if tokenBudget <= 0 {
		tokenBudget = a.cfg.AppConfig.TokenBudget
	}
	verifyCommands := append([]string(nil), a.cfg.VerifyCommands...)
	if len(verifyCommands) == 0 {
		verifyCommands = append([]string(nil), a.cfg.AppConfig.VerifyCommands...)
	}
	a.mu.Unlock()
	if prov == nil {
		err := fmt.Errorf("provider is not configured")
		emit(Event{Type: EventError, Err: err})
		return "", err
	}

	a.mu.Lock()
	a.turnCounter++
	turn := a.turnCounter
	a.mu.Unlock()

	if strings.TrimSpace(userPrompt) != "" {
		userMsg := provider.Message{Role: provider.RoleUser, Content: userPrompt}
		a.mu.Lock()
		a.messages = append(a.messages, userMsg)
		a.mu.Unlock()
		reportPersistenceError(a.persistStructuredMessage(turn, userMsg))
	}

	var finalText strings.Builder
	totalToolCalls := 0
	mutated := false
	compactedThisRun := false
	iterations := 0

	finish := func() (string, error) {
		if len(verifyCommands) > 0 && mutated && runCtx.Err() == nil {
			a.runVerification(runCtx, turn, verifyCommands, &finalText, emit)
		}
		return finalText.String(), nil
	}

	for {
		if err := contextErr(); err != nil {
			return finalText.String(), err
		}
		iterations++
		if iterations > maxIterations {
			err := fmt.Errorf("maximum iterations limit (%d) reached without a final response", maxIterations)
			emit(Event{Type: EventError, Err: err})
			return finalText.String(), err
		}

		suffix := a.effectiveSuffix()
		a.mu.Lock()
		prov = a.cfg.Provider
		model := a.cfg.ActiveModel
		configuredMaxCtx := a.cfg.MaxContextTokens
		sysPrefix := a.systemPrefix
		thinkLvl := a.cfg.ThinkingLevel
		maxTok := a.cfg.MaxTokens
		lastUsed := a.tokenCounter.LastContextUsed
		cm := a.cfg.ContextManager
		currentMsgs := append([]provider.Message(nil), a.messages...)
		usageTotals := a.tokenCounter
		appCfg := a.cfg.AppConfig
		a.mu.Unlock()

		if tokenBudget > 0 {
			usedTotal := usageTotals.TotalInput + usageTotals.TotalOutput + usageTotals.TotalReasoning + usageTotals.TotalCacheRead + usageTotals.TotalCacheWrite
			if usedTotal >= tokenBudget {
				err := fmt.Errorf("token budget exceeded (%d/%d tokens)", usedTotal, tokenBudget)
				emit(Event{Type: EventError, Err: err})
				return finalText.String(), err
			}
		}

		maxCtx := appCfg.EffectiveContextWindow(model, configuredMaxCtx)
		if maxCtx <= 0 {
			maxCtx = configuredMaxCtx
		}

		var specs []provider.ToolSpec
		if a.cfg.Registry != nil {
			specs = a.cfg.Registry.Specs()
		}
		var prof config.ThinkingProfile
		if model != "" {
			prof = appCfg.Models[model]
		}

		// Preflight context estimate covers system prompt, tools and the current
		// history so a resumed/huge session compacts before hitting a hard error.
		if cm != nil && !compactedThisRun {
			preflightReq := provider.ChatRequest{
				Model:           model,
				SystemPrefix:    sysPrefix,
				SystemSuffix:    suffix,
				Messages:        currentMsgs,
				Tools:           specs,
				ThinkingLevel:   thinkLvl,
				ThinkingProfile: prof,
				MaxTokens:       maxTok,
			}
			estimated := provider.EstimateRequestTokens(preflightReq)
			pressure := lastUsed
			if estimated > pressure {
				pressure = estimated
			}
			if cm.ShouldAutoCompact(pressure, maxCtx) {
				compactedThisRun = true
				summary, cErr := a.CompactNow(runCtx)
				if summary != "" {
					emit(Event{Type: EventCompact, Summary: summary})
				}
				if cErr != nil {
					emit(Event{Type: EventDiagnostic, Kind: "compaction_error", IsError: true, Err: cErr})
				}
				a.mu.Lock()
				currentMsgs = append([]provider.Message(nil), a.messages...)
				a.mu.Unlock()
			}
		}

		if cm != nil {
			msgTurns := inferMessageTurn(currentMsgs)
			maxTurn := 0
			if len(msgTurns) > 0 {
				maxTurn = msgTurns[len(msgTurns)-1]
			}
			currentMsgs = cm.PruneOldToolOutputs(currentMsgs, maxTurn)
		}

		req := provider.ChatRequest{
			Model:           model,
			SystemPrefix:    sysPrefix,
			SystemSuffix:    suffix,
			Messages:        currentMsgs,
			Tools:           specs,
			ThinkingLevel:   thinkLvl,
			ThinkingProfile: prof,
			MaxTokens:       maxTok,
		}

		var stepText strings.Builder
		var stepThinking strings.Builder
		var thinkingBlocks []provider.ThinkingBlock
		var toolCalls []provider.ToolCall
		var actualUsage *provider.Usage
		var streamErr error

	streamLoop:
		for attempt := 0; attempt <= maxStreamRetries; attempt++ {
			stepText.Reset()
			stepThinking.Reset()
			thinkingBlocks = nil
			toolCalls = nil
			actualUsage = nil
			streamErr = nil

			stream, err := prov.ChatStream(runCtx, req)
			if err != nil {
				if ctxErr := contextErr(); ctxErr != nil {
					return finalText.String(), ctxErr
				}
				if provider.IsRetryable(err) && attempt < maxStreamRetries {
					emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying stream start (%d/%d): %v", attempt+1, maxStreamRetries, err), Err: err})
					if waitErr := waitForRetry(runCtx, attempt); waitErr != nil {
						return finalText.String(), waitErr
					}
					continue streamLoop
				}
				emit(Event{Type: EventError, Err: err})
				return finalText.String(), err
			}

			for ev := range stream {
				if runCtx.Err() != nil {
					streamErr = runCtx.Err()
					break
				}
				switch ev.Type {
				case provider.EventTextDelta:
					stepText.WriteString(ev.Delta)
					emit(Event{Type: EventTextDelta, Delta: ev.Delta})
				case provider.EventThinkingDelta:
					stepThinking.WriteString(ev.Delta)
					emit(Event{Type: EventThinkingDelta, Delta: ev.Delta})
				case provider.EventThinkingDone:
					if ev.ThinkingBlock != nil {
						thinkingBlocks = append(thinkingBlocks, *ev.ThinkingBlock)
						emit(Event{Type: EventThinkingDone, Thinking: ev.ThinkingBlock})
					}
				case provider.EventToolCall:
					if ev.ToolCall != nil {
						toolCalls = append(toolCalls, *ev.ToolCall)
					}
				case provider.EventUsage:
					if ev.Usage != nil {
						cp := *ev.Usage
						actualUsage = &cp
					}
				case provider.EventError:
					if ev.Err != nil {
						streamErr = ev.Err
					}
				}
			}

			if runCtx.Err() != nil || streamErr == context.Canceled {
				break streamLoop
			}
			hasOutput := stepText.Len() > 0 || stepThinking.Len() > 0 || len(toolCalls) > 0 || len(thinkingBlocks) > 0
			if streamErr == nil {
				if hasOutput {
					break streamLoop
				}
				// A completed stream with no text, thinking, or tool calls is
				// treated as an incomplete response and retried like a transient
				// failure; after exhausting retries it fails explicitly.
				streamErr = fmt.Errorf("provider returned an empty response")
				if attempt < maxStreamRetries {
					emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying empty response (%d/%d)", attempt+1, maxStreamRetries), Err: streamErr})
					if waitErr := waitForRetry(runCtx, attempt); waitErr != nil {
						return finalText.String(), waitErr
					}
					continue streamLoop
				}
				break streamLoop
			}
			// Only retry failures that produced no partial output; retrying
			// after deltas were already shown would duplicate or corrupt text.
			if !hasOutput && provider.IsRetryable(streamErr) && attempt < maxStreamRetries {
				emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying failed stream (%d/%d): %v", attempt+1, maxStreamRetries, streamErr), Err: streamErr})
				if waitErr := waitForRetry(runCtx, attempt); waitErr != nil {
					return finalText.String(), waitErr
				}
				continue streamLoop
			}
			break streamLoop
		}

		if runCtx.Err() != nil || streamErr == context.Canceled {
			if ctxErr := contextErr(); ctxErr != nil {
				return finalText.String(), ctxErr
			}
			emit(Event{Type: EventCanceled, Err: context.Canceled})
			return finalText.String(), context.Canceled
		}
		if streamErr != nil {
			emit(Event{Type: EventError, Err: streamErr})
			if stepText.Len() > 0 {
				// Preserve already-streamed text as explicit partial output so
				// callers never mistake it for a complete response.
				emit(Event{Type: EventDiagnostic, Kind: "partial_response", IsError: true, Summary: "stream interrupted before completion; preserving partial output", Err: streamErr})
				if finalText.Len() > 0 {
					finalText.WriteString("\n\n")
				}
				finalText.WriteString(stepText.String())
				finalText.WriteString("\n\n[Partial response: stream interrupted before completion]")
			}
			return finalText.String(), streamErr
		}

		assistantMsg := provider.Message{
			Role:      provider.RoleAssistant,
			Content:   stepText.String(),
			Thinking:  thinkingBlocks,
			ToolCalls: toolCalls,
		}

		a.mu.Lock()
		a.messages = append(a.messages, assistantMsg)
		recUsage := a.tokenCounter.Record(req, stepText.String(), stepThinking.String(), actualUsage)
		a.mu.Unlock()

		emit(Event{Type: EventUsage, Usage: &recUsage})
		if stepText.String() != "" || len(toolCalls) > 0 || len(thinkingBlocks) > 0 {
			reportPersistenceError(a.persistStructuredMessage(turn, assistantMsg))
		}

		if len(toolCalls) > 0 {
			totalToolCalls += len(toolCalls)
			if totalToolCalls > maxToolCalls {
				err := fmt.Errorf("maximum tool calls limit (%d) exceeded", maxToolCalls)
				// Keep history valid even when aborting before execution.
				for _, tc := range toolCalls {
					a.mu.Lock()
					a.messages = append(a.messages, provider.Message{
						Role: provider.RoleTool,
						ToolResults: []provider.ToolResult{{
							ToolCallID: tc.ID, Name: tc.Name, Content: err.Error(), IsError: true,
						}},
					})
					a.mu.Unlock()
				}
				emit(Event{Type: EventError, Err: err})
				return finalText.String(), err
			}
			sess := a.buildSessionContext(turn)
			var callMutated bool
			results, callMutated := a.executeToolCallsParallel(runCtx, sess, toolCalls, emit)
			if callMutated {
				mutated = true
			}
			toolMsg := provider.Message{
				Role:        provider.RoleTool,
				ToolResults: results,
			}
			a.mu.Lock()
			a.messages = append(a.messages, toolMsg)
			a.mu.Unlock()
			reportPersistenceError(a.persistStructuredMessage(turn, toolMsg))

			if ctxErr := contextErr(); ctxErr != nil {
				return finalText.String(), ctxErr
			}
		}

		injected := a.drainQueuedPrompts(turn, reportPersistenceError)
		if len(injected) > 0 {
			if stepText.String() != "" {
				if finalText.Len() > 0 {
					finalText.WriteString("\n\n")
				}
				finalText.WriteString(stepText.String())
			}
			continue
		}

		if len(toolCalls) > 0 {
			continue
		}

		if stepText.String() != "" {
			if finalText.Len() > 0 {
				finalText.WriteString("\n\n")
			}
			finalText.WriteString(stepText.String())
		}
		return finish()
	}
}

func errorsIsCanceled(err error) bool {
	return err == context.Canceled
}

// VerifyNow executes the supplied verification commands through the
// registered bash tool using the current session permission mode and returns a
// concrete command-by-command report.
func (a *Agent) VerifyNow(ctx context.Context, commands []string) (string, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var bash tools.Tool
	if a.cfg.Registry != nil {
		if impl, ok := a.cfg.Registry.Get("bash"); ok {
			bash = impl
		}
	}
	if bash == nil {
		return "", true, fmt.Errorf("bash tool is not registered")
	}
	a.mu.Lock()
	turn := a.turnCounter
	if turn <= 0 {
		turn = 1
	}
	a.mu.Unlock()
	sess := a.buildSessionContext(turn)
	var b strings.Builder
	failed := false
	for _, raw := range commands {
		cmdText := strings.TrimSpace(raw)
		if cmdText == "" {
			continue
		}
		args, _ := json.Marshal(map[string]string{"command": cmdText})
		res, err := bash.Execute(ctx, sess, args)
		if err != nil {
			res = tools.ExecResult{IsError: true, Output: err.Error()}
		}
		status := "ok"
		if res.IsError {
			status = "failed"
			failed = true
		}
		fmt.Fprintf(&b, "[%s] %s\n", status, cmdText)
		if strings.TrimSpace(res.Output) != "" {
			for _, line := range strings.Split(strings.TrimRight(res.Output, "\n"), "\n") {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}
	return strings.TrimSpace(b.String()), failed, nil
}

func (a *Agent) runVerification(ctx context.Context, turn int64, commands []string, finalText *strings.Builder, emit func(Event)) {
	var bash tools.Tool
	if a.cfg.Registry != nil {
		if impl, ok := a.cfg.Registry.Get("bash"); ok {
			bash = impl
		}
	}
	sess := a.buildSessionContext(turn)
	var report strings.Builder
	report.WriteString("\n\nVerification Results:\n")
	for _, cmdText := range commands {
		cmdText = strings.TrimSpace(cmdText)
		if cmdText == "" {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		var res tools.ExecResult
		if bash == nil {
			res = tools.ExecResult{IsError: true, Output: "verification failed: bash tool is not registered"}
		} else {
			args, _ := json.Marshal(map[string]string{"command": cmdText})
			out, err := bash.Execute(ctx, sess, args)
			if err != nil {
				out = tools.ExecResult{IsError: true, Output: err.Error()}
			}
			res = out
		}
		status := "ok"
		if res.IsError {
			status = "failed"
		}
		emit(Event{Type: EventVerify, Summary: fmt.Sprintf("%s: %s", status, cmdText), Output: res.Output, IsError: res.IsError})
		fmt.Fprintf(&report, "- [%s] %s\n", status, cmdText)
		if strings.TrimSpace(res.Output) != "" {
			for _, line := range strings.Split(strings.TrimRight(res.Output, "\n"), "\n") {
				fmt.Fprintf(&report, "    %s\n", line)
			}
		}
	}
	finalText.WriteString(report.String())
}

func (a *Agent) executeToolCallsParallel(
	ctx context.Context,
	sess *tools.SessionContext,
	calls []provider.ToolCall,
	emit func(Event),
) ([]provider.ToolResult, bool) {
	results := make([]provider.ToolResult, len(calls))
	var mutatedMu sync.Mutex
	mutated := false
	markMutated := func(call provider.ToolCall, res tools.ExecResult) {
		if res.IsError {
			return
		}
		if res.Mutated || strings.TrimSpace(res.MutatedPath) != "" {
			mutatedMu.Lock()
			mutated = true
			mutatedMu.Unlock()
		}
	}
	var wg sync.WaitGroup

	for i, tc := range calls {
		wg.Add(1)
		go func(idx int, call provider.ToolCall) {
			defer wg.Done()
			emit(Event{Type: EventToolStart, ToolCall: &call})

			if ctx.Err() != nil {
				res := tools.ExecResult{IsError: true, Output: ctx.Err().Error()}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			if a.cfg.Registry == nil {
				res := tools.ExecResult{IsError: true, Output: "tool registry is not configured"}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			toolImpl, ok := a.cfg.Registry.Get(call.Name)
			if !ok {
				res := tools.ExecResult{IsError: true, Output: fmt.Sprintf("unknown tool %q", call.Name)}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			rawArgs := call.Arguments
			if len(rawArgs) == 0 {
				rawArgs = json.RawMessage(`{}`)
			}
			res, err := toolImpl.Execute(ctx, sess, rawArgs)
			if err != nil {
				res = tools.ExecResult{IsError: true, Output: err.Error()}
			}
			markMutated(call, res)
			results[idx] = provider.ToolResult{
				ToolCallID: call.ID,
				Name:       call.Name,
				Content:    res.Output,
				IsError:    res.IsError,
			}
			emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
		}(i, tc)
	}

	wg.Wait()
	mutatedMu.Lock()
	defer mutatedMu.Unlock()
	return results, mutated
}

func (a *Agent) drainQueuedPrompts(turn int64, reportErr func(error)) []QueuedPrompt {
	if a.cfg.Queue == nil {
		return nil
	}
	items := a.cfg.Queue.DequeueAll()
	if len(items) == 0 {
		return nil
	}
	a.mu.Lock()
	for _, it := range items {
		a.messages = append(a.messages, provider.Message{
			Role:    provider.RoleUser,
			Content: it.Content,
		})
	}
	a.mu.Unlock()
	for _, it := range items {
		msg := provider.Message{Role: provider.RoleUser, Content: it.Content}
		reportErr(a.persistStructuredMessage(turn, msg))
	}
	return items
}
