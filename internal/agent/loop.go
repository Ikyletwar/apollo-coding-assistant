package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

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
)

type Event struct {
	Type     EventType
	Delta    string
	Thinking *provider.ThinkingBlock
	ToolCall *provider.ToolCall
	Result   *tools.ExecResult
	Usage    *provider.Usage
	Summary  string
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
	a.mu.Unlock()
}

func (a *Agent) SetModel(model string) {
	a.mu.Lock()
	a.cfg.ActiveModel = strings.TrimSpace(model)
	a.mu.Unlock()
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

func (a *Agent) persistMessage(turn int64, role, content string) {
	if a.cfg.Store == nil || a.cfg.SessionID == "" {
		return
	}
	_, _ = a.cfg.Store.AddMessage(a.cfg.SessionID, turn, role, content)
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
	a.mu.Unlock()
	return summary, nil
}

func (a *Agent) Run(ctx context.Context, userPrompt string, onEvent func(Event)) (string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	if runCtx.Err() != nil {
		emit(Event{Type: EventCanceled, Err: runCtx.Err()})
		return "", runCtx.Err()
	}

	a.mu.Lock()
	prov := a.cfg.Provider
	a.mu.Unlock()
	if prov == nil {
		err := fmt.Errorf("provider is not configured")
		emit(Event{Type: EventError, Err: err})
		return "", err
	}

	a.mu.Lock()
	a.turnCounter++
	turn := a.turnCounter
	if strings.TrimSpace(userPrompt) != "" {
		msg := provider.Message{Role: provider.RoleUser, Content: userPrompt}
		a.messages = append(a.messages, msg)
		a.mu.Unlock()
		a.persistMessage(turn, string(provider.RoleUser), userPrompt)
	} else {
		a.mu.Unlock()
	}

	var finalText strings.Builder

	for {
		if runCtx.Err() != nil {
			emit(Event{Type: EventCanceled, Err: runCtx.Err()})
			return finalText.String(), runCtx.Err()
		}

		a.mu.Lock()
		prov = a.cfg.Provider
		model := a.cfg.ActiveModel
		maxCtx := a.cfg.MaxContextTokens
		sysPrefix := a.systemPrefix
		thinkLvl := a.cfg.ThinkingLevel
		maxTok := a.cfg.MaxTokens
		lastUsed := a.tokenCounter.LastContextUsed
		cm := a.cfg.ContextManager
		a.mu.Unlock()

		if cm != nil && cm.ShouldAutoCompact(lastUsed, maxCtx) {
			summary, cErr := a.CompactNow(runCtx)
			if cErr == nil && summary != "" {
				emit(Event{Type: EventCompact, Summary: summary})
			}
		}

		a.mu.Lock()
		currentMsgs := append([]provider.Message(nil), a.messages...)
		a.mu.Unlock()

		if cm != nil {
			msgTurns := inferMessageTurn(currentMsgs)
			maxTurn := 0
			if len(msgTurns) > 0 {
				maxTurn = msgTurns[len(msgTurns)-1]
			}
			currentMsgs = cm.PruneOldToolOutputs(currentMsgs, maxTurn)
		}

		var specs []provider.ToolSpec
		if a.cfg.Registry != nil {
			specs = a.cfg.Registry.Specs()
		}

		var prof config.ThinkingProfile
		if model != "" {
			prof = a.cfg.AppConfig.Models[model]
		}

		req := provider.ChatRequest{
			Model:           model,
			SystemPrefix:    sysPrefix,
			SystemSuffix:    a.effectiveSuffix(),
			Messages:        currentMsgs,
			Tools:           specs,
			ThinkingLevel:   thinkLvl,
			ThinkingProfile: prof,
			MaxTokens:       maxTok,
		}

		stream, err := prov.ChatStream(runCtx, req)
		if err != nil {
			if runCtx.Err() != nil {
				emit(Event{Type: EventCanceled, Err: runCtx.Err()})
				return finalText.String(), runCtx.Err()
			}
			emit(Event{Type: EventError, Err: err})
			return finalText.String(), err
		}

		var stepText strings.Builder
		var stepThinking strings.Builder
		var thinkingBlocks []provider.ThinkingBlock
		var toolCalls []provider.ToolCall
		var actualUsage *provider.Usage
		var streamErr error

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
			emit(Event{Type: EventCanceled, Err: context.Canceled})
			return finalText.String(), context.Canceled
		}
		if streamErr != nil {
			emit(Event{Type: EventError, Err: streamErr})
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
		if stepText.String() != "" {
			a.persistMessage(turn, string(provider.RoleAssistant), stepText.String())
		}

		if len(toolCalls) > 0 {
			sess := a.buildSessionContext(turn)
			results := a.executeToolCallsParallel(runCtx, sess, toolCalls, emit)
			if runCtx.Err() != nil {
				emit(Event{Type: EventCanceled, Err: runCtx.Err()})
				return finalText.String(), runCtx.Err()
			}
			toolMsg := provider.Message{
				Role:        provider.RoleTool,
				ToolResults: results,
			}
			a.mu.Lock()
			a.messages = append(a.messages, toolMsg)
			a.mu.Unlock()

			var toolSummary []string
			for _, tr := range results {
				prefix := "ok"
				if tr.IsError {
					prefix = "err"
				}
				toolSummary = append(toolSummary, fmt.Sprintf("[%s:%s] %s", tr.Name, prefix, tr.Content))
			}
			a.persistMessage(turn, string(provider.RoleTool), strings.Join(toolSummary, "\n"))
		}

		injected := a.drainQueuedPrompts(turn)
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
		return finalText.String(), nil
	}
}

func (a *Agent) executeToolCallsParallel(
	ctx context.Context,
	sess *tools.SessionContext,
	calls []provider.ToolCall,
	emit func(Event),
) []provider.ToolResult {
	results := make([]provider.ToolResult, len(calls))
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
	return results
}

func (a *Agent) drainQueuedPrompts(turn int64) []QueuedPrompt {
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
		a.persistMessage(turn, string(provider.RoleUser), it.Content)
	}
	return items
}
