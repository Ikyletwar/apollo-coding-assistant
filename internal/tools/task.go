package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	// MaxSubagentDepth restricts sub-agents to a single level (no nested task calls).
	MaxSubagentDepth = 1
	// MaxSubagentIterations caps reasoning+tool loop iterations per sub-agent run.
	MaxSubagentIterations = 10
)

// SubagentMode defines the capability profile of a spawned sub-agent.
type SubagentMode string

const (
	SubagentExplore SubagentMode = "explore"
	SubagentWorker  SubagentMode = "worker"
)

func parseSubagentMode(raw string) (SubagentMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "explore":
		return SubagentExplore, nil
	case "worker":
		return SubagentWorker, nil
	default:
		return "", fmt.Errorf("invalid subagent mode %q: expected \"explore\" or \"worker\"", raw)
	}
}

// SubagentTurnRequest represents one model inference step inside a sub-agent.
type SubagentTurnRequest struct {
	Provider     string
	Model        string
	SystemPrompt string
	Messages     []provider.Message
	Tools        []provider.ToolSpec
}

// SubagentTurnResponse contains the model's output for a single sub-agent step.
type SubagentTurnResponse struct {
	Usage     provider.Usage
	Text      string
	ToolCalls []provider.ToolCall
}

// SubagentRunner executes a single model turn for a sub-agent, optionally
// targeting a dedicated subagent_model.
type SubagentRunner interface {
	RunTurn(ctx context.Context, req SubagentTurnRequest) (SubagentTurnResponse, error)
}

// TaskToolConfig configures the isolated single-level sub-agent tool.
type TaskToolConfig struct {
	Registry              *Registry
	Boundary              *Boundary
	Runner                SubagentRunner
	DefaultModel          string
	SubagentModel         string
	MaxIterations         int
	MaxParallelToolCalls  int
	InheritedSystemPrefix string
	InheritedSystemSuffix string
}

// TaskTool spawns an isolated sub-agent (MaxDepth = 1, anti-recursion, max 10
// iterations) supporting parallel invocations and "explore" or "worker" modes.
type TaskTool struct {
	registry              *Registry
	boundary              *Boundary
	runner                SubagentRunner
	defaultModel          string
	subagentModel         string
	maxIterations         int
	maxParallelToolCalls  int
	mu                    sync.RWMutex
	inheritedSystemPrefix string
	inheritedSystemSuffix string
}

// NewTaskTool constructs a TaskTool with safe defaults.
func NewTaskTool(cfg TaskToolConfig) *TaskTool {
	maxIter := cfg.MaxIterations
	if maxIter <= 0 {
		maxIter = MaxSubagentIterations
	}
	return &TaskTool{
		registry:              cfg.Registry,
		boundary:              cfg.Boundary,
		runner:                cfg.Runner,
		defaultModel:          strings.TrimSpace(cfg.DefaultModel),
		subagentModel:         strings.TrimSpace(cfg.SubagentModel),
		maxIterations:         maxIter,
		maxParallelToolCalls:  NormalizeMaxParallelToolCalls(cfg.MaxParallelToolCalls),
		inheritedSystemPrefix: strings.TrimSpace(cfg.InheritedSystemPrefix),
		inheritedSystemSuffix: strings.TrimSpace(cfg.InheritedSystemSuffix),
	}
}

// SetInheritedSystemPrompt updates the harness/instruction/skill context that
// child sub-agents inherit. Parent instructions are bounded by prompt.Build
// before reaching this point and remain lower-authority than harness policy.
func (t *TaskTool) SetInheritedSystemPrompt(prefix, suffix string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.inheritedSystemPrefix = strings.TrimSpace(prefix)
	t.inheritedSystemSuffix = strings.TrimSpace(suffix)
	t.mu.Unlock()
}

func (t *TaskTool) inheritedPrompt() (string, string) {
	if t == nil {
		return "", ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.inheritedSystemPrefix, t.inheritedSystemSuffix
}

// SetMaxIterations updates the per-subagent loop cap for subsequent calls.
func (t *TaskTool) SetMaxIterations(n int) {
	if t == nil || n <= 0 {
		return
	}
	t.mu.Lock()
	t.maxIterations = n
	t.mu.Unlock()
}

// SetModels updates the default and dedicated sub-agent model IDs. Called
// whenever the parent model switches so subagents use the same configuration.
func (t *TaskTool) SetModels(defaultModel, subagentModel string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.defaultModel = strings.TrimSpace(defaultModel)
	t.subagentModel = strings.TrimSpace(subagentModel)
	t.mu.Unlock()
}

func (t *TaskTool) models() (string, string) {
	if t == nil {
		return "", ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.defaultModel, t.subagentModel
}

func (t *TaskTool) iterationLimit() int {
	if t == nil {
		return MaxSubagentIterations
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.maxIterations <= 0 {
		return MaxSubagentIterations
	}
	return t.maxIterations
}

func (t *TaskTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "task",
		Description: "Launch an isolated single-level sub-agent only when the user explicitly requests sub-agents, delegation, or parallel agent work; otherwise work independently. Supports \"explore\" (read-only) and \"worker\" (mutating with shared locks/snapshots/mode permissions) modes, max depth 1 and max 10 iterations.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"prompt": {"type": "string", "description": "Focused task instructions for the sub-agent"},
				"mode": {"type": "string", "enum": ["explore", "worker"], "description": "Sub-agent mode: \"explore\" (read-only, default) or \"worker\" (allows edits/commands per active permission mode)"},
				"model": {"type": "string", "description": "Optional model override for this sub-agent"}
			},
			"required": ["prompt"]
		}`),
	}
}

type taskArgs struct {
	Prompt string `json:"prompt"`
	Mode   string `json:"mode"`
	Model  string `json:"model"`
}

func (t *TaskTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	if sess != nil && sess.Depth >= MaxSubagentDepth {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("sub-agent recursion blocked: current depth %d reached MaxDepth %d", sess.Depth, MaxSubagentDepth),
		}, nil
	}

	var in taskArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for task: %v", err)}, nil
	}
	promptText := strings.TrimSpace(in.Prompt)
	if promptText == "" {
		return ExecResult{IsError: true, Output: "prompt must not be empty"}, nil
	}

	subMode, err := parseSubagentMode(in.Mode)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if t.runner == nil {
		return ExecResult{IsError: true, Output: "sub-agent runner is not configured"}, nil
	}
	if t.registry == nil {
		return ExecResult{IsError: true, Output: "tool registry is not configured"}, nil
	}

	model := strings.TrimSpace(in.Model)
	if model == "" {
		defaultModel, subagentModel := t.models()
		model = subagentModel
		if model == "" {
			model = defaultModel
		}
	}

	childSess := newChildSubagentContext(sess)
	allowedTools, allowedMap := t.selectSubagentTools(subMode)
	sysPrompt := buildSubagentSystemPrompt(subMode, sess)
	if inheritedPrefix, inheritedSuffix := t.inheritedPrompt(); inheritedPrefix != "" || inheritedSuffix != "" {
		var b strings.Builder
		if inheritedPrefix != "" {
			b.WriteString(inheritedPrefix)
			b.WriteString("\n\n")
		}
		b.WriteString("# Sub-Agent Role\n")
		b.WriteString(sysPrompt)
		if inheritedSuffix != "" {
			b.WriteString("\n\n")
			b.WriteString(inheritedSuffix)
		}
		sysPrompt = strings.TrimSpace(b.String())
	}
	maxIterations := t.iterationLimit()

	// Isolated conversation history per sub-agent invocation.
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: promptText},
	}

	mutated := false
	spent := 0
	for iter := 1; iter <= maxIterations; iter++ {
		if err := ctx.Err(); err != nil {
			return ExecResult{
				Mutated: mutated,
				IsError: true,
				Output:  fmt.Sprintf("sub-agent canceled at iteration %d: %v", iter, err),
				Summary: fmt.Sprintf("Task (%s) canceled", subMode),
			}, nil
		}

		resp, err := t.runner.RunTurn(ctx, SubagentTurnRequest{
			Model:        model,
			SystemPrompt: sysPrompt,
			Messages:     cloneMessages(msgs),
			Tools:        allowedTools,
		})
		if err != nil {
			return ExecResult{
				Mutated: mutated,
				IsError: true,
				Output:  fmt.Sprintf("sub-agent failed at iteration %d: %v", iter, err),
				Summary: fmt.Sprintf("Task (%s) error", subMode),
			}, nil
		}
		spent += resp.Usage.Total()
		if spent > 64000 {
			return ExecResult{IsError: true, Mutated: mutated, Output: "sub-agent token cap exceeded (64000)"}, nil
		}

		if len(resp.ToolCalls) == 0 {
			finalText := strings.TrimSpace(resp.Text)
			if finalText == "" {
				return ExecResult{IsError: true, Mutated: mutated, Output: "sub-agent returned empty output", Summary: fmt.Sprintf("Task (%s) empty response", subMode)}, nil
			}
			finalText = LimitToolOutput(finalText, DefaultToolOutputTokenLimit)
			return ExecResult{
				Output:  finalText,
				Summary: fmt.Sprintf("Task (%s, %d/%d iters)", subMode, iter, maxIterations),
				Mutated: mutated,
			}, nil
		}

		msgs = append(msgs, provider.Message{
			Role:      provider.RoleAssistant,
			Content:   resp.Text,
			ToolCalls: append([]provider.ToolCall(nil), resp.ToolCalls...),
		})

		results, changed := t.executeToolCallsParallel(ctx, childSess, resp.ToolCalls, allowedMap)
		mutated = mutated || changed
		msgs = append(msgs, provider.Message{
			Role:        provider.RoleTool,
			ToolResults: results,
		})
	}

	return ExecResult{
		Mutated: mutated,
		IsError: true,
		Output:  fmt.Sprintf("sub-agent reached maximum iteration limit (%d) without a final response", maxIterations),
		Summary: fmt.Sprintf("Task (%s) max %d iters", subMode, maxIterations),
	}, nil
}

func newChildSubagentContext(parent *SessionContext) *SessionContext {
	if parent == nil {
		child := NewSessionContext("", 0, ModeNormal, nil, nil)
		child.Depth = MaxSubagentDepth
		return child
	}
	parent.mu.RLock()
	sessionID, turn, depth, snaps, approve := parent.SessionID, parent.Turn, parent.Depth, parent.Snapshots, parent.Approve
	secrets := append([]string(nil), parent.secretValues...)
	parent.mu.RUnlock()
	child := NewSessionContext(sessionID, turn, parent.getMode(), approve, snaps)
	child.Depth = depth + 1
	child.SetSecretValues(secrets)
	return child
}

func (t *TaskTool) selectSubagentTools(mode SubagentMode) ([]provider.ToolSpec, map[string]Tool) {
	specs := t.registry.Specs()
	allowed := make([]provider.ToolSpec, 0, len(specs))
	allowedMap := make(map[string]Tool, len(specs))

	for _, sp := range specs {
		// Anti-recursion: sub-agents can never invoke task.
		if sp.Name == "task" {
			continue
		}
		if mode == SubagentExplore && !isExploreAllowedTool(sp.Name) {
			continue
		}
		toolImpl, ok := t.registry.Get(sp.Name)
		if !ok {
			continue
		}
		allowed = append(allowed, sp)
		allowedMap[sp.Name] = toolImpl
	}
	return allowed, allowedMap
}

func isExploreAllowedTool(name string) bool {
	switch name {
	case "read_file", "grep", "glob", "load_skill":
		return true
	default:
		return false
	}
}

func buildSubagentSystemPrompt(mode SubagentMode, parent *SessionContext) string {
	activeMode := ModeNormal
	if parent != nil {
		activeMode = parent.getMode()
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are an isolated Apollo sub-agent running in %q mode (depth %d/%d, max %d iterations).\n",
		mode, MaxSubagentDepth, MaxSubagentDepth, MaxSubagentIterations)
	sb.WriteString("- You cannot spawn further sub-agents.\n")
	sb.WriteString("- Be concise, factual, and report exact file paths, findings, or edits.\n")
	if mode == SubagentExplore {
		sb.WriteString("- Explore mode is strictly read-only: inspect files/search and synthesize findings without modifying files or running mutating commands.\n")
	} else {
		fmt.Fprintf(&sb, "- Worker mode inherits parent permission mode %q; respect all path boundaries and approval rules.\n", activeMode)
	}
	return strings.TrimSpace(sb.String())
}

func (t *TaskTool) executeToolCallsParallel(
	ctx context.Context,
	childSess *SessionContext,
	calls []provider.ToolCall,
	allowedMap map[string]Tool,
) ([]provider.ToolResult, bool) {
	results := make([]provider.ToolResult, len(calls))
	t.mu.RLock()
	limit := t.maxParallelToolCalls
	t.mu.RUnlock()
	t.mu.RLock()
	boundary := t.boundary
	t.mu.RUnlock()
	outcomes := ExecuteToolCallsParallelWithBoundary(ctx, boundary, calls, limit, func(ctx context.Context, call provider.ToolCall) (ExecResult, error) {
		if call.Name == "task" {
			return ExecResult{IsError: true, Output: "nested task calls are forbidden"}, nil
		}
		toolImpl, ok := allowedMap[call.Name]
		if !ok {
			return ExecResult{IsError: true, Output: fmt.Sprintf("tool %q is not available in this sub-agent mode", call.Name)}, nil
		}
		return toolImpl.Execute(ctx, childSess, call.Arguments)
	}, ParallelHooks{})
	for i, outcome := range outcomes {
		results[i] = provider.ToolResult{
			ToolCallID: outcome.Call.ID,
			Name:       outcome.Call.Name,
			Content:    LimitToolOutput(FrameUntrustedToolOutput(outcome.Call.Name, outcome.ExecResult.Output), DefaultToolOutputTokenLimit),
			IsError:    outcome.ExecResult.IsError,
		}
	}
	mutated := false
	for _, outcome := range outcomes {
		mutated = mutated || outcome.ExecResult.Mutated
	}
	return results, mutated
}

func cloneMessages(in []provider.Message) []provider.Message {
	out := make([]provider.Message, len(in))
	for i, m := range in {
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
