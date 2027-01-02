package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
)

// LoadSkillTool loads the full instructions of a discovered SKILL.md on demand.
type LoadSkillTool struct {
	globalDir   string
	projectRoot string
}

// NewLoadSkillTool creates a LoadSkillTool resolving global (~/.config/apollo/skills)
// and project (.apollo/skills) skills.
func NewLoadSkillTool(globalDir, projectRoot string) *LoadSkillTool {
	return &LoadSkillTool{
		globalDir:   globalDir,
		projectRoot: projectRoot,
	}
}

func (t *LoadSkillTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "load_skill",
		Description: "Load the instructions of a named skill (SKILL.md) on demand when a task matches its description. Optionally pass resource to load one listed skill resource file with a bounded, traversal-safe read.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "Exact skill name from the Available Skills list"},
				"resource": {"type": "string", "description": "Optional relative resource path listed by the skill (for example references/guide.md)"}
			},
			"required": ["name"]
		}`),
	}
}

type loadSkillArgs struct {
	Name     string `json:"name"`
	Resource string `json:"resource"`
}

const (
	maxLoadedSkillOutputBytes  = 72 * 1024
	maxLoadedSkillResources    = 20
	maxLoadedSkillResourcePath = 160
)

func truncateSkillRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

func (t *LoadSkillTool) Execute(ctx context.Context, _ *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in loadSkillArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for load_skill: %v", err)}, nil
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return ExecResult{IsError: true, Output: "skill name must not be empty"}, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ExecResult{IsError: true, Output: ctx.Err().Error()}, nil
	}

	if resource := strings.TrimSpace(in.Resource); resource != "" {
		content, _, err := prompt.LoadSkillResource(t.globalDir, t.projectRoot, name, resource, prompt.MaxSkillResourceBytes)
		if err != nil {
			return ExecResult{IsError: true, Output: err.Error()}, nil
		}
		out := fmt.Sprintf("# Skill Resource: %s / %s\n\n%s", name, resource, strings.TrimSpace(content))
		bounded, truncated := boundSkillToolOutputWithStatus(out)
		out = FrameUntrustedToolOutput("load_skill_resource", bounded)
		return ExecResult{
			Output:           out,
			Summary:          fmt.Sprintf("Loaded skill resource %q from %q", resource, name),
			TruncationReason: truncationReason(truncated, "skill_output_limit"),
		}, nil
	}

	sk, err := prompt.LoadSkill(t.globalDir, t.projectRoot, name)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# Skill: %s (%s)\n\n%s", sk.Name, sk.Scope, strings.TrimSpace(sk.Body))
	resourceListCapped := false
	if len(sk.Resources) > 0 {
		sb.WriteString("\n\n## Skill Resources (load with load_skill resource=...)\n")
		limit := len(sk.Resources)
		if limit > maxLoadedSkillResources {
			limit = maxLoadedSkillResources
		}
		for _, r := range sk.Resources[:limit] {
			fmt.Fprintf(&sb, "- %s (%d bytes)\n", truncateSkillRunes(r.Path, maxLoadedSkillResourcePath), r.Size)
		}
		if len(sk.Resources) > limit {
			resourceListCapped = true
			fmt.Fprintf(&sb, "- ... (+%d more resources)\n", len(sk.Resources)-limit)
		}
	}
	bounded, truncated := boundSkillToolOutputWithStatus(sb.String())
	out := FrameUntrustedToolOutput("load_skill", bounded)
	reason := "skill_resource_list_limit"
	if truncated {
		reason = "skill_output_limit"
	} else if !resourceListCapped {
		reason = ""
	}
	return ExecResult{
		Output:           out,
		Summary:          fmt.Sprintf("Loaded skill %q (%s)", sk.Name, sk.Scope),
		TruncationReason: reason,
	}, nil
}

func truncationReason(truncated bool, reason string) string {
	if truncated {
		return reason
	}
	return ""
}

func boundSkillToolOutputWithStatus(out string) (string, bool) {
	if len(out) <= maxLoadedSkillOutputBytes {
		return out, false
	}
	cut := out[:maxLoadedSkillOutputBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "\n\n[... skill output truncated to fit tool output budget ...]", true
}

// Registry stores named tools safely for lookup and schema export.
type Registry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

// Register adds or replaces a tool by its Spec().Name.
func (r *Registry) Register(t Tool) error {
	if t == nil {
		return fmt.Errorf("tool must not be nil")
	}
	spec := t.Spec()
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return fmt.Errorf("tool name must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
	return nil
}

// Get returns a tool by name if registered.
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// Specs returns all registered tool specifications in registration order.
func (r *Registry) Specs() []provider.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]provider.ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		if t, ok := r.tools[name]; ok {
			out = append(out, t.Spec())
		}
	}
	return out
}

// SetSubagentPrompt updates the inherited system prompt used by the task tool
// when it is registered in this registry.
func (r *Registry) SetSubagentPrompt(prefix, suffix string) {
	if r == nil {
		return
	}
	if t, ok := r.Get("task"); ok {
		if taskTool, ok := t.(*TaskTool); ok {
			taskTool.SetInheritedSystemPrompt(prefix, suffix)
		}
	}
}

// SetSubagentMaxIterations updates the iteration cap for the registered task tool.
func (r *Registry) SetSubagentMaxIterations(n int) {
	if r == nil {
		return
	}
	if t, ok := r.Get("task"); ok {
		if taskTool, ok := t.(*TaskTool); ok {
			taskTool.SetMaxIterations(n)
		}
	}
}

// SetSubagentMaxParallelToolCalls configures concurrency in subsequent subagent batches.
func (r *Registry) SetSubagentMaxParallelToolCalls(n int) {
	if impl, ok := r.Get("task"); ok {
		if task, ok := impl.(*TaskTool); ok {
			task.mu.Lock()
			task.maxParallelToolCalls = NormalizeMaxParallelToolCalls(n)
			task.mu.Unlock()
		}
	}
}

// SetSubagentModels updates the default/subagent model IDs on the registered
// task tool so model switching stays consistent across parent and children.
func (r *Registry) SetSubagentModels(defaultModel, subagentModel string) {
	if r == nil {
		return
	}
	if t, ok := r.Get("task"); ok {
		if taskTool, ok := t.(*TaskTool); ok {
			taskTool.SetModels(defaultModel, subagentModel)
		}
	}
}

// SetBashSecretValues configures exact environment values that non-admin shell
// commands must not inherit.
func (r *Registry) SetBashSecretValues(values []string) {
	if r == nil {
		return
	}
	if t, ok := r.Get("bash"); ok {
		if bashTool, ok := t.(*BashTool); ok {
			bashTool.SetSecretEnvValues(values)
		}
	}
}

// NewDefaultPhase4Registry builds a Registry pre-populated with read_file,
// write_file, edit_file, grep, glob, and load_skill.
func NewDefaultPhase4Registry(boundary *Boundary, locks *FileLockMap, globalDir string) (*Registry, error) {
	if boundary == nil {
		return nil, fmt.Errorf("boundary is required")
	}
	if locks == nil {
		locks = NewFileLockMap()
	}

	reg := NewRegistry()
	for _, t := range []Tool{
		NewReadFileTool(boundary, locks),
		NewWriteFileTool(boundary, locks),
		NewEditFileTool(boundary, locks),
		NewGrepTool(boundary),
		NewGlobTool(boundary),
		NewLoadSkillTool(globalDir, boundary.Root()),
	} {
		if err := reg.Register(t); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// NewDefaultPhase5Registry builds a Registry pre-populated with the Phase 4
// tools plus the bash execution tool.
func NewDefaultPhase5Registry(boundary *Boundary, locks *FileLockMap, globalDir string) (*Registry, error) {
	reg, err := NewDefaultPhase4Registry(boundary, locks, globalDir)
	if err != nil {
		return nil, err
	}
	if err := reg.Register(NewBashTool(boundary)); err != nil {
		return nil, err
	}
	return reg, nil
}

// NewDefaultPhase6Registry builds a Registry pre-populated with Phase 5 tools
// plus the single-level sub-agent task tool.
func NewDefaultPhase6Registry(
	boundary *Boundary,
	locks *FileLockMap,
	globalDir string,
	runner SubagentRunner,
	defaultModel string,
	subagentModel string,
) (*Registry, error) {
	reg, err := NewDefaultPhase5Registry(boundary, locks, globalDir)
	if err != nil {
		return nil, err
	}
	taskTool := NewTaskTool(TaskToolConfig{
		Registry:      reg,
		Boundary:      boundary,
		Runner:        runner,
		DefaultModel:  defaultModel,
		SubagentModel: subagentModel,
	})
	if err := reg.Register(taskTool); err != nil {
		return nil, err
	}
	return reg, nil
}

// NewDefaultPhase6WithMCPRegistry builds the Phase 6 registry and optionally registers MCP.
func NewDefaultPhase6WithMCPRegistry(boundary *Boundary, locks *FileLockMap, globalDir string, runner SubagentRunner, defaultModel, subagentModel string, client mcp.Client) (*Registry, error) {
	reg, err := NewDefaultPhase6Registry(boundary, locks, globalDir, runner, defaultModel, subagentModel)
	if err != nil {
		return nil, err
	}
	if client != nil {
		if err := reg.Register(NewMCPTool(client)); err != nil {
			return nil, err
		}
	}
	return reg, nil
}
