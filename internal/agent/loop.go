package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/redact"
	"github.com/apollo-cli/apollo/internal/tools"
)

type Config struct {
	Provider         provider.Provider
	Router           *provider.Router
	Ledger           *provider.Ledger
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

	// DebugLog optionally receives bounded, redacted structured JSON lines for
	// diagnostics, tool timings, retries, compaction, and approvals. It never
	// receives prompt/tool content or secret values.
	DebugLog io.Writer

	// Runtime safety limits. Zero values select safe defaults (or unlimited
	// for budgets/timeouts).
	MaxIterations        int
	MaxToolCalls         int
	TokenBudget          int
	RunTimeout           time.Duration
	VerifyCommands       []string
	VerifyRepairAttempts int
}

type EventType string

const (
	EventTextDelta     EventType = "text_delta"
	EventThinkingDelta EventType = "thinking_delta"
	EventThinkingDone  EventType = "thinking_done"
	EventToolStart     EventType = "tool_start"
	EventToolPreparing EventType = "tool_preparing"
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

	// Structured diagnostic fields. These never include prompt/tool content by
	// default and are safe for headless JSON output and redacted debug logs.
	RequestID          string
	Generation         uint64
	Attempt            int
	EstimatedTokens    int
	ActualTokens       int
	TruncationReason   string
	ApprovalSource     string
	ProviderErrorClass string
	Duration           time.Duration
}

type Agent struct {
	cfg              Config
	permissionMode   tools.PermissionMode
	systemPrefix     string
	systemSuffix     string
	pins             []string
	messages         []provider.Message
	tokenCounter     provider.HybridTokenCounter
	turnCounter      int64
	lastPersistID    int64
	lastVerification *VerificationReport
	secretValues     []string
	sessionCtx       *tools.SessionContext
	requestSeq       int64
	runGeneration    uint64
	debugMu          sync.Mutex
	mu               sync.Mutex
}

func (a *Agent) nextRequestID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requestSeq++
	return fmt.Sprintf("req-%d", a.requestSeq)
}

func (a *Agent) currentSecretValues() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.secretValues...)
}

type diagnosticLogRecord struct {
	Time               string `json:"time"`
	SessionID          string `json:"session_id,omitempty"`
	Type               string `json:"type"`
	Kind               string `json:"kind,omitempty"`
	Tool               string `json:"tool,omitempty"`
	RequestID          string `json:"request_id,omitempty"`
	Generation         uint64 `json:"generation,omitempty"`
	Attempt            int    `json:"attempt,omitempty"`
	EstimatedTokens    int    `json:"estimated_tokens,omitempty"`
	ActualTokens       int    `json:"actual_tokens,omitempty"`
	TruncationReason   string `json:"truncation_reason,omitempty"`
	ApprovalSource     string `json:"approval_source,omitempty"`
	ProviderErrorClass string `json:"provider_error_class,omitempty"`
	DurationMS         int64  `json:"duration_ms,omitempty"`
	IsError            bool   `json:"is_error,omitempty"`
	Summary            string `json:"summary,omitempty"`
	Error              string `json:"error,omitempty"`
}

func writeDiagnosticLog(w io.Writer, mu *sync.Mutex, sessionID string, ev Event, secrets []string) {
	if w == nil {
		return
	}
	switch ev.Type {
	case EventTextDelta, EventThinkingDelta, EventThinkingDone, EventToolPreparing:
		return
	}
	rec := diagnosticLogRecord{
		Time:               time.Now().UTC().Format(time.RFC3339Nano),
		SessionID:          sessionID,
		Type:               string(ev.Type),
		Kind:               ev.Kind,
		RequestID:          ev.RequestID,
		Generation:         ev.Generation,
		Attempt:            ev.Attempt,
		EstimatedTokens:    ev.EstimatedTokens,
		ActualTokens:       ev.ActualTokens,
		TruncationReason:   ev.TruncationReason,
		ApprovalSource:     ev.ApprovalSource,
		ProviderErrorClass: ev.ProviderErrorClass,
		DurationMS:         ev.Duration.Milliseconds(),
		IsError:            ev.IsError,
		Summary:            redact.Text(ev.Summary, secrets),
	}
	if ev.ToolCall != nil {
		rec.Tool = ev.ToolCall.Name
	}
	if ev.Result != nil && ev.ApprovalSource == "" {
		rec.ApprovalSource = ev.Result.ApprovalSource
	}
	if ev.Err != nil {
		rec.Error = redact.Text(ev.Err.Error(), secrets)
		if rec.ProviderErrorClass == "" {
			rec.ProviderErrorClass = string(provider.ClassifyError(ev.Err))
		}
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	line = append(line, '\n')
	mu.Lock()
	_, _ = w.Write(line)
	mu.Unlock()
}

func New(cfg Config) *Agent {
	if cfg.Ledger == nil {
		budget := cfg.TokenBudget
		if budget <= 0 {
			budget = cfg.AppConfig.TokenBudget
		}
		cfg.Ledger = provider.NewLedger(budget)
	}
	cfg.Provider = provider.Meter(cfg.Provider, cfg.Ledger)
	if cfg.Router != nil {
		cfg.Router.SetLedger(cfg.Ledger)
	}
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
	secrets := cfg.AppConfig.SecretValues()
	if reg := cfg.Registry; reg != nil {
		reg.SetSubagentPrompt(cfg.SystemPrefix, cfg.SystemSuffix)
		reg.SetSubagentModels(cfg.ActiveModel, cfg.AppConfig.SubagentModel)
		reg.SetBashSecretValues(secrets)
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
		secretValues:   secrets,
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
	if a.cfg.Router != nil {
		_ = a.cfg.Router.Set(provider.ModelRef{Provider: a.cfg.Router.Active().Provider, Model: model}, a.cfg.Provider)
	}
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

// SetDetectedThinking replaces runtime-only reasoning metadata discovered from
// provider catalogs. The map and option slices are copied so callers cannot
// mutate agent state concurrently.
func (a *Agent) SetDetectedThinking(thinking map[string]config.DetectedThinking) {
	copied := make(map[string]config.DetectedThinking, len(thinking))
	for name, entry := range thinking {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		entry.Options = append([]string(nil), entry.Options...)
		copied[name] = entry
	}
	a.mu.Lock()
	a.cfg.AppConfig.DetectedThinking = copied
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
	a.cfg.Provider = provider.Meter(p, a.cfg.Ledger)
	a.mu.Unlock()
}

// SelectModel atomically publishes an already-built adapter and model.
func (a *Agent) SelectModel(ref provider.ModelRef, p provider.Provider) error {
	a.mu.Lock()
	if p == nil {
		if a.cfg.Router == nil {
			a.cfg.ActiveModel = ref.Model
			reg, subagentModel := a.cfg.Registry, a.cfg.AppConfig.SubagentModel
			a.mu.Unlock()
			if reg != nil {
				reg.SetSubagentModels(ref.Model, subagentModel)
			}
			return nil
		}
		p = a.cfg.Provider
	}
	if p == nil {
		a.mu.Unlock()
		return fmt.Errorf("provider is not configured")
	}
	if a.cfg.Router != nil {
		if err := a.cfg.Router.Set(ref, p); err != nil {
			a.mu.Unlock()
			return err
		}
	}
	a.cfg.Provider, a.cfg.ActiveModel = provider.Meter(p, a.cfg.Ledger), ref.Model
	reg, subagentModel := a.cfg.Registry, a.cfg.AppConfig.SubagentModel
	a.mu.Unlock()
	if reg != nil {
		reg.SetSubagentModels(ref.Model, subagentModel)
	}
	return nil
}

// SetSecretValues updates exact environment values filtered from non-admin
// shell child processes and redacted from approval previews (for example after
// a newly connected provider adds a configuration-held API key while the
// process is running).
func (a *Agent) SetSecretValues(values []string) {
	if a == nil {
		return
	}
	cleaned := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	a.mu.Lock()
	a.secretValues = cleaned
	reg := a.cfg.Registry
	a.mu.Unlock()
	if reg != nil {
		reg.SetBashSecretValues(cleaned)
	}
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
	a.cfg.Ledger.Reset()
	a.lastPersistID = 0
	a.lastVerification = nil
	a.sessionCtx = nil
	a.mu.Unlock()
}

// RestoreSession replaces the agent's in-memory conversation with persisted
// history, binds it to sessionID, restores pinned notes, and resumes turn
// numbering after nextTurn.
func (a *Agent) RestoreSession(sessionID string, messages []provider.Message, pins []string, nextTurn int64) {
	sessionID = strings.TrimSpace(sessionID)
	var lastPersistID int64
	if a.cfg.Store != nil && sessionID != "" {
		if maxID, err := a.cfg.Store.MaxMessageID(sessionID); err == nil {
			lastPersistID = maxID
		}
	}
	a.mu.Lock()
	a.cfg.SessionID = sessionID
	a.messages = cloneMessageSlice(messages)
	a.pins = append([]string(nil), pins...)
	a.turnCounter = nextTurn
	a.tokenCounter = provider.HybridTokenCounter{}
	a.cfg.Ledger.Reset()
	a.lastPersistID = lastPersistID
	a.lastVerification = nil
	a.sessionCtx = nil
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
	if a.cfg.Ledger != nil {
		return a.cfg.Ledger.Totals()
	}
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
	appCfg := a.cfg.AppConfig
	maxTok := appCfg.EffectiveMaxOutputTokens(model, a.cfg.MaxTokens)
	if a.cfg.Router != nil {
		var resolved provider.ModelRef
		var err error
		prov, resolved, err = a.cfg.Router.Resolve(provider.ModelRef{})
		if err != nil {
			a.mu.Unlock()
			return "", err
		}
		model = resolved.Model
	}
	prof := appCfg.ModelThinkingProfile(model)
	maxTok = appCfg.EffectiveMaxOutputTokens(model, a.cfg.MaxTokens)
	a.mu.Unlock()

	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	req := provider.ChatRequest{
		Purpose:         "init",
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
	secrets := append([]string(nil), a.secretValues...)
	mode := a.permissionMode
	if mode == "" {
		mode = tools.ModeNormal
	}
	sessionID := a.cfg.SessionID
	store := a.cfg.Store
	var snapshots tools.SnapshotRecorder
	if store != nil {
		snapshots = store
	}
	if a.sessionCtx == nil || a.sessionCtx.SessionID != sessionID {
		a.sessionCtx = tools.NewSessionContext(sessionID, turn, mode, approve, snapshots)
	}
	base := a.sessionCtx
	a.mu.Unlock()
	sess := base.ForkForCall(turn, mode, approve, snapshots)
	sess.SetSecretValues(secrets)
	return sess
}

func formatSuffix(baseSuffix string, pins []string) string {
	base := strings.TrimSpace(baseSuffix)
	cleanPins := make([]string, 0, len(pins))
	seen := make(map[string]bool, len(pins))
	for _, p := range pins {
		t := strings.TrimSpace(p)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		cleanPins = append(cleanPins, t)
	}
	if len(cleanPins) == 0 {
		return base
	}
	// Single source of truth for runtime pins: if the base suffix already
	// contains a pinned-context section (for example from prompt.Build), replace
	// it instead of emitting a duplicate copy.
	base = stripPinnedSessionContext(base)
	var b strings.Builder
	if base != "" {
		b.WriteString(base)
		b.WriteString("\n\n")
	}
	b.WriteString("# Pinned Session Context\n")
	for i, p := range cleanPins {
		fmt.Fprintf(&b, "%d. %s\n", i+1, p)
	}
	return strings.TrimSpace(b.String())
}

// stripPinnedSessionContext removes any pinned-session block from a dynamic
// suffix so Agent pins and prompt-built pins can never be sent twice.
func stripPinnedSessionContext(suffix string) string {
	if !strings.Contains(suffix, "# Pinned Session Context") {
		return strings.TrimSpace(suffix)
	}
	lines := strings.Split(suffix, "\n")
	kept := make([]string, 0, len(lines))
	skipping := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# Pinned Session Context") {
			skipping = true
			continue
		}
		if skipping {
			if strings.HasPrefix(trimmed, "# ") {
				skipping = false
			} else {
				continue
			}
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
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

func storedMessageFromProvider(msg provider.Message) (db.StoredMessage, error) {
	metaBytes, err := json.Marshal(struct {
		Kind    string           `json:"kind"`
		Message provider.Message `json:"message"`
	}{Kind: "provider_message", Message: msg})
	if err != nil {
		return db.StoredMessage{}, fmt.Errorf("marshal message metadata: %w", err)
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
	return db.StoredMessage{
		Role:     string(msg.Role),
		Content:  content,
		Metadata: string(metaBytes),
	}, nil
}

func (a *Agent) persistStructuredMessage(turn int64, msg provider.Message) error {
	stored, err := storedMessageFromProvider(msg)
	if err != nil {
		return err
	}
	return a.persistStoredMessages(turn, stored)
}

// persistStoredMessages writes one or more transcript rows transactionally and
// updates the high-water mark used by compaction checkpoints.
func (a *Agent) persistStoredMessages(turn int64, msgs ...db.StoredMessage) error {
	if a.cfg.Store == nil || a.cfg.SessionID == "" {
		return nil
	}
	ids, err := a.cfg.Store.AddStructuredMessages(a.cfg.SessionID, turn, msgs)
	if err != nil {
		return err
	}
	a.mu.Lock()
	for _, id := range ids {
		if id > a.lastPersistID {
			a.lastPersistID = id
		}
	}
	a.mu.Unlock()
	return nil
}

// persistTurnMessages atomically persists an assistant message together with
// the tool-result message that answers all of its tool calls.
func (a *Agent) persistTurnMessages(turn int64, msgs ...provider.Message) error {
	stored := make([]db.StoredMessage, 0, len(msgs))
	for _, msg := range msgs {
		item, err := storedMessageFromProvider(msg)
		if err != nil {
			return err
		}
		stored = append(stored, item)
	}
	return a.persistStoredMessages(turn, stored...)
}

// placeholderToolMessage builds synthetic error results for tool calls that
// could not execute (for example because the run was canceled or hit the tool
// call limit), keeping history protocol-valid.
func placeholderToolMessage(calls []provider.ToolCall, reason string) provider.Message {
	results := make([]provider.ToolResult, len(calls))
	for i, tc := range calls {
		results[i] = provider.ToolResult{
			ToolCallID: tc.ID,
			Name:       tc.Name,
			Content:    reason,
			IsError:    true,
		}
	}
	return provider.Message{Role: provider.RoleTool, ToolResults: results}
}

// compactHistory summarizes msgs and atomically swaps the in-memory history.
// When a session store is configured, the compacted messages and checkpoint
// watermark are persisted before the in-memory history is replaced, so a
// persistence failure leaves the original history intact.
func (a *Agent) compactHistory(ctx context.Context, msgs []provider.Message) (string, bool, error) {
	a.mu.Lock()
	model := a.cfg.ActiveModel
	sysPrefix := a.systemPrefix
	sysSuffix := a.systemSuffix
	pins := append([]string(nil), a.pins...)
	cm := a.cfg.ContextManager
	throughID := a.lastPersistID
	a.mu.Unlock()
	if cm == nil {
		return "", false, fmt.Errorf("context manager is not configured")
	}

	result, err := cm.Compact(ctx, msgs, model, sysPrefix)
	if err != nil {
		return "", false, err
	}
	if !result.Compacted {
		return "", false, nil
	}
	compacted := result.Messages
	summary := result.Summary
	estTokens := provider.EstimateRequestTokens(provider.ChatRequest{
		SystemPrefix: sysPrefix,
		SystemSuffix: formatSuffix(sysSuffix, pins),
		Messages:     compacted,
	})

	a.mu.Lock()
	sessionID := a.cfg.SessionID
	store := a.cfg.Store
	if store != nil && sessionID != "" {
		payload, marshalErr := json.Marshal(compacted)
		if marshalErr != nil {
			a.mu.Unlock()
			return summary, true, fmt.Errorf("compaction checkpoint encode failed: %w", marshalErr)
		}
		if saveErr := store.SaveCompaction(db.CompactionState{
			SessionID:        sessionID,
			Summary:          summary,
			ThroughMessageID: throughID,
			MessagesJSON:     string(payload),
		}); saveErr != nil {
			a.mu.Unlock()
			return summary, true, fmt.Errorf("compaction checkpoint persistence failed: %w", saveErr)
		}
	}
	a.messages = compacted
	a.tokenCounter.LastContextUsed = estTokens
	a.mu.Unlock()
	return summary, true, nil
}

func (a *Agent) CompactNow(ctx context.Context) (string, bool, error) {
	a.mu.Lock()
	msgs := cloneMessageSlice(a.messages)
	a.mu.Unlock()
	return a.compactHistory(ctx, msgs)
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

	a.mu.Lock()
	a.runGeneration++
	generation := a.runGeneration
	debugLog := a.cfg.DebugLog
	sessionID := a.cfg.SessionID
	a.mu.Unlock()

	var emitMu sync.Mutex
	emit := func(ev Event) {
		if ev.Generation == 0 {
			ev.Generation = generation
		}
		writeDiagnosticLog(debugLog, &a.debugMu, sessionID, ev, a.currentSecretValues())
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
	repairAttempts := a.cfg.VerifyRepairAttempts
	if repairAttempts <= 0 {
		repairAttempts = a.cfg.AppConfig.VerifyRepairAttempts
	}
	if repairAttempts < 0 {
		repairAttempts = 0
	}
	if repairAttempts > MaxVerifyRepairAttempts {
		repairAttempts = MaxVerifyRepairAttempts
	}
	a.mu.Unlock()
	a.clearLastVerification()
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
	iterations := 0
	repairsUsed := 0

	for {
		if err := contextErr(); err != nil {
			return finalText.String(), err
		}
		requestID := a.nextRequestID()
		iterations++
		if iterations > maxIterations {
			err := fmt.Errorf("maximum iterations limit (%d) reached without a final response", maxIterations)
			emit(Event{Type: EventError, Err: err, RequestID: requestID})
			return finalText.String(), err
		}

		suffix := a.effectiveSuffix()
		a.mu.Lock()
		prov = a.cfg.Provider
		model := a.cfg.ActiveModel
		configuredMaxCtx := a.cfg.MaxContextTokens
		sysPrefix := a.systemPrefix
		thinkLvl := a.cfg.ThinkingLevel
		maxTok := a.cfg.AppConfig.EffectiveMaxOutputTokens(model, a.cfg.MaxTokens)
		lastUsed := a.tokenCounter.LastContextUsed
		cm := a.cfg.ContextManager
		currentMsgs := append([]provider.Message(nil), a.messages...)
		usageTotals := a.cfg.Ledger.Totals()
		appCfg := a.cfg.AppConfig
		router := a.cfg.Router
		a.mu.Unlock()
		if router != nil {
			var ref provider.ModelRef
			var err error
			prov, ref, err = router.Resolve(provider.ModelRef{})
			if err != nil {
				return finalText.String(), err
			}
			model = ref.Model
		}

		if tokenBudget > 0 {
			usedTotal := usageTotals.Total()
			if usedTotal >= tokenBudget {
				err := fmt.Errorf("token budget exceeded (%d/%d tokens)", usedTotal, tokenBudget)
				emit(Event{Type: EventError, Err: err, RequestID: requestID, ActualTokens: usedTotal})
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
			prof = appCfg.ModelThinkingProfile(model)
		}

		// Prune old tool outputs before checking pressure so compaction decisions
		// use the same history that will actually be sent.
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
		reserve := reservedOutputTokens(maxTok, maxCtx)
		estimated := provider.EstimateRequestTokens(req) + reserve
		pressure := lastUsed
		if estimated > pressure {
			pressure = estimated
		}
		// Preflight compaction is repeatable across the run: each request is
		// re-evaluated, so tool-heavy runs can compact again when pressure grows.
		compactionTriggered := cm != nil && maxCtx > 0 && cm.ShouldAutoCompact(pressure, maxCtx)
		var compactionDuration time.Duration
		var compactionBefore, compactionAfter int
		compactionSummary := ""
		compactionRan := false
		if compactionTriggered {
			a.mu.Lock()
			compactionInput := cloneMessageSlice(a.messages)
			a.mu.Unlock()
			compactionStart := time.Now()
			summary, compacted, cErr := a.compactHistory(runCtx, compactionInput)
			compactionDuration = time.Since(compactionStart)
			if cErr != nil {
				emit(Event{Type: EventDiagnostic, Kind: "compaction_error", IsError: true, Err: cErr, RequestID: requestID, ProviderErrorClass: string(provider.ClassifyError(cErr))})
				err := fmt.Errorf("automatic context compaction failed: %w", cErr)
				emit(Event{Type: EventError, Err: err, RequestID: requestID, ProviderErrorClass: string(provider.ClassifyError(err))})
				return finalText.String(), err
			}
			if compacted {
				compactionRan = true
				compactionSummary = summary
				compactionBefore = estimated
				a.mu.Lock()
				currentMsgs = append([]provider.Message(nil), a.messages...)
				a.mu.Unlock()
				req.Messages = currentMsgs
				estimated = provider.EstimateRequestTokens(req) + reserve
				pressure = estimated
				compactionAfter = estimated
			}
		}
		if cm != nil && maxCtx > 0 && (estimated > maxCtx || (compactionTriggered && cm.ShouldAutoCompact(pressure, maxCtx))) {
			prunedMsgs := cm.PruneToolOutputsBeyondRecent(currentMsgs, 2)
			prunedReq := req
			prunedReq.Messages = prunedMsgs
			prunedEstimate := provider.EstimateRequestTokens(prunedReq) + reserve
			if prunedEstimate < estimated {
				currentMsgs = prunedMsgs
				req.Messages = prunedMsgs
				estimated = prunedEstimate
			}
		}
		if maxCtx > 0 && estimated > maxCtx {
			err := fmt.Errorf("context window exceeded: estimated %d tokens (including %d output reserve) exceeds limit %d", estimated, reserve, maxCtx)
			emit(Event{Type: EventError, Err: err, RequestID: requestID, EstimatedTokens: estimated, TruncationReason: "context_window_exceeded"})
			return finalText.String(), err
		}
		if compactionRan && compactionSummary != "" {
			emit(Event{Type: EventCompact, Summary: compactionSummary, RequestID: requestID, Kind: "compaction", EstimatedTokens: compactionBefore, ActualTokens: compactionAfter, TruncationReason: "auto_compaction", Duration: compactionDuration})
		}

		var stepText strings.Builder
		var stepThinking strings.Builder
		var thinkingBlocks []provider.ThinkingBlock
		var toolCalls []provider.ToolCall
		var actualUsage *provider.Usage
		var streamErr error

		streamCtx := provider.WithAttemptBudget(runCtx, provider.DefaultRetryPolicy().MaxRetries+1)
		var streamStarted time.Time
		var attemptUsed int
	streamLoop:
		for attempt := 0; attempt <= maxStreamRetries; attempt++ {
			stepText.Reset()
			stepThinking.Reset()
			thinkingBlocks = nil
			toolCalls = nil
			actualUsage = nil
			streamErr = nil
			attemptUsed = attempt + 1
			streamStarted = time.Now()

			stream, err := prov.ChatStream(streamCtx, req)
			if err != nil {
				if ctxErr := contextErr(); ctxErr != nil {
					return finalText.String(), ctxErr
				}
				if provider.IsRetryable(err) && attempt < maxStreamRetries {
					emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying stream start (%d/%d): %v", attempt+1, maxStreamRetries, err), Err: err, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(err)), Duration: time.Since(streamStarted)})
					if waitErr := waitForRetry(runCtx, attempt); waitErr != nil {
						return finalText.String(), waitErr
					}
					continue streamLoop
				}
				emit(Event{Type: EventError, Err: err, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(err)), Duration: time.Since(streamStarted)})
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
				case provider.EventToolPreparing:
					emit(Event{Type: EventToolPreparing})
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
					emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying empty response (%d/%d)", attempt+1, maxStreamRetries), Err: streamErr, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(streamErr)), Duration: time.Since(streamStarted)})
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
				emit(Event{Type: EventDiagnostic, Kind: "stream_retry", Summary: fmt.Sprintf("retrying failed stream (%d/%d): %v", attempt+1, maxStreamRetries, streamErr), Err: streamErr, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(streamErr)), Duration: time.Since(streamStarted)})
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
			emit(Event{Type: EventError, Err: streamErr, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(streamErr)), Duration: time.Since(streamStarted)})
			if stepText.Len() > 0 {
				// Preserve already-streamed text as explicit partial output so
				// callers never mistake it for a complete response.
				emit(Event{Type: EventDiagnostic, Kind: "partial_response", IsError: true, Summary: "stream interrupted before completion; preserving partial output", Err: streamErr, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ProviderErrorClass: string(provider.ClassifyError(streamErr)), Duration: time.Since(streamStarted)})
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

		emit(Event{Type: EventUsage, Usage: &recUsage, RequestID: requestID, Attempt: attemptUsed, EstimatedTokens: estimated, ActualTokens: recUsage.Total(), Duration: time.Since(streamStarted)})
		if len(toolCalls) == 0 && (stepText.String() != "" || len(thinkingBlocks) > 0) {
			reportPersistenceError(a.persistStructuredMessage(turn, assistantMsg))
		}

		if len(toolCalls) > 0 {
			totalToolCalls += len(toolCalls)
			if totalToolCalls > maxToolCalls {
				err := fmt.Errorf("maximum tool calls limit (%d) exceeded", maxToolCalls)
				// Persist placeholder error results with the assistant call so
				// resumed history remains protocol-valid.
				toolMsg := placeholderToolMessage(toolCalls, err.Error())
				a.mu.Lock()
				a.messages = append(a.messages, toolMsg)
				a.mu.Unlock()
				reportPersistenceError(a.persistTurnMessages(turn, assistantMsg, toolMsg))
				emit(Event{Type: EventError, Err: err, RequestID: requestID})
				return finalText.String(), err
			}
			sess := a.buildSessionContext(turn)
			var callMutated bool
			results, callMutated := a.executeToolCallsParallel(runCtx, sess, toolCalls, emit, toolOutputTokenLimit(maxCtx), generation, requestID)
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
			reportPersistenceError(a.persistTurnMessages(turn, assistantMsg, toolMsg))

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
		if len(verifyCommands) == 0 || !mutated || runCtx.Err() != nil {
			return finalText.String(), nil
		}
		report := a.executeVerification(runCtx, turn, verifyCommands, true, emit)
		a.setLastVerification(report)
		if report.Passed {
			appendVerificationReport(&finalText, report)
			return finalText.String(), nil
		}
		if repairsUsed < repairAttempts && runCtx.Err() == nil {
			repairsUsed++
			repairMsg := provider.Message{Role: provider.RoleUser, Content: formatVerificationRepairPrompt(report)}
			a.mu.Lock()
			a.messages = append(a.messages, repairMsg)
			a.mu.Unlock()
			reportPersistenceError(a.persistStructuredMessage(turn, repairMsg))
			continue
		}
		appendVerificationReport(&finalText, report)
		err := &VerificationError{Report: report}
		emit(Event{Type: EventError, Err: err, RequestID: requestID})
		return finalText.String(), err
	}
}

func errorsIsCanceled(err error) bool {
	return err == context.Canceled
}

func (a *Agent) executeToolCallsParallel(
	ctx context.Context,
	sess *tools.SessionContext,
	calls []provider.ToolCall,
	emit func(Event),
	maxOutputTokens int,
	generation uint64,
	requestID string,
) ([]provider.ToolResult, bool) {
	outcomes := tools.ExecuteToolCallsParallelWithBoundary(ctx, a.cfg.Boundary, calls, a.cfg.AppConfig.MaxParallelToolCalls, func(ctx context.Context, call provider.ToolCall) (tools.ExecResult, error) {
		callSess := sess
		if sess != nil {
			callSess = sess.ForkForCall(sess.Turn, sess.Mode, sess.Approve, sess.Snapshots)
		}
		start := time.Now()
		if a.cfg.Registry == nil {
			return tools.ExecResult{IsError: true, Output: "tool registry is not configured", Duration: time.Since(start), ApprovalSource: tools.ResolveApprovalSource(callSess, tools.DefaultApprovalSource(callSess))}, nil
		}
		impl, ok := a.cfg.Registry.Get(call.Name)
		if !ok {
			return tools.ExecResult{IsError: true, Output: fmt.Sprintf("unknown tool %q", call.Name), Duration: time.Since(start), ApprovalSource: tools.ResolveApprovalSource(callSess, tools.DefaultApprovalSource(callSess))}, nil
		}
		args := call.Arguments
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		res, err := impl.Execute(ctx, callSess, args)
		if res.Duration == 0 {
			res.Duration = time.Since(start)
		}
		if res.ApprovalSource == "" {
			res.ApprovalSource = tools.ResolveApprovalSource(callSess, tools.DefaultApprovalSource(callSess))
		}
		if res.TruncationReason == "" {
			framed := tools.FrameUntrustedToolOutput(call.Name, res.Output)
			if _, truncated := tools.LimitToolOutputWithStatus(framed, maxOutputTokens); truncated {
				res.TruncationReason = "tool_output_limit"
			}
		}
		return res, err
	}, tools.ParallelHooks{
		OnStart: func(_ int, call provider.ToolCall) {
			emit(Event{Type: EventToolStart, ToolCall: &call, RequestID: requestID, Generation: generation})
		},
		OnEnd: func(_ int, call provider.ToolCall, result tools.ExecResult) {
			emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &result, RequestID: requestID, Generation: generation, ApprovalSource: result.ApprovalSource, TruncationReason: result.TruncationReason, Duration: result.Duration})
		},
	})
	results := make([]provider.ToolResult, len(outcomes))
	mutated := false
	for i, outcome := range outcomes {
		res := outcome.ExecResult
		limited, _ := tools.LimitToolOutputWithStatus(tools.FrameUntrustedToolOutput(outcome.Call.Name, res.Output), maxOutputTokens)
		results[i] = provider.ToolResult{
			ToolCallID: outcome.Call.ID,
			Name:       outcome.Call.Name,
			Content:    limited,
			IsError:    res.IsError,
		}
		if res.Mutated || strings.TrimSpace(res.MutatedPath) != "" {
			mutated = true
		}
	}
	return results, mutated
}

// toolOutputTokenLimit derives a per-result token cap from the active context
// window. A single result may use at most one third of the window and never
// more than the configured default cap.
func toolOutputTokenLimit(maxContext int) int {
	limit := tools.DefaultToolOutputTokenLimit
	if maxContext > 0 {
		third := maxContext / 3
		if third > 0 && third < limit {
			limit = third
		}
	}
	return limit
}

// reservedOutputTokens is the output allowance included in preflight context
// checks. Configured output limits are honored; otherwise a conservative default
// is used, clamped for very small synthetic/custom windows.
func reservedOutputTokens(maxTokens, maxContext int) int {
	if maxTokens > 0 {
		return maxTokens
	}
	const defaultReserve = 8192
	if maxContext <= 0 {
		return defaultReserve
	}
	reserve := defaultReserve
	if quarter := maxContext / 4; reserve > quarter {
		reserve = quarter
	}
	if reserve < 1 {
		reserve = 1
	}
	return reserve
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
