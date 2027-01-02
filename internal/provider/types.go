// Package provider implements dual OpenAI and Anthropic streaming adapters,
// cross-vendor thinking normalization, hybrid token estimation, and retry logic.
package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/config"
)

// ModelRef identifies provider and model independently. Empty Provider means
// active provider; this keeps old unqualified model configuration compatible.
type ModelRef struct {
	Provider string
	Model    string
}

// Router resolves model calls at call time. State swaps under one lock, so a
// failed provider build can never expose a half-switched adapter.
type Router struct {
	mu        sync.RWMutex
	active    ModelRef
	providers map[string]Provider
	ledger    *Ledger
}

func NewRouter(active ModelRef, providers map[string]Provider) *Router {
	p := make(map[string]Provider, len(providers))
	for name, prov := range providers {
		p[name] = prov
	}
	return &Router{active: active, providers: p}
}

func (r *Router) Set(ref ModelRef, prov Provider) error {
	if prov == nil {
		return fmt.Errorf("provider is not configured")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	name := strings.TrimSpace(ref.Provider)
	if name == "" {
		name = strings.TrimSpace(r.active.Provider)
	}
	r.providers[name] = Meter(prov, r.ledger)
	r.active = ModelRef{Provider: name, Model: strings.TrimSpace(ref.Model)}
	return nil
}

func (r *Router) Resolve(ref ModelRef) (Provider, ModelRef, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if ref.Provider == "" {
		parts := strings.SplitN(ref.Model, "/", 2)
		if len(parts) == 2 && r.providers[parts[0]] != nil {
			ref = ModelRef{Provider: parts[0], Model: parts[1]}
		}
	}
	resolved := r.active
	if strings.TrimSpace(ref.Provider) != "" {
		resolved.Provider = strings.TrimSpace(ref.Provider)
	}
	if strings.TrimSpace(ref.Model) != "" {
		resolved.Model = strings.TrimSpace(ref.Model)
	}
	prov := r.providers[resolved.Provider]
	if prov == nil {
		return nil, resolved, fmt.Errorf("provider %q is not configured", resolved.Provider)
	}
	if resolved.Model == "" {
		return nil, resolved, fmt.Errorf("model is not configured")
	}
	return prov, resolved, nil
}

func (r *Router) Active() ModelRef { r.mu.RLock(); defer r.mu.RUnlock(); return r.active }

func (r *Router) SetLedger(ledger *Ledger) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ledger = ledger
	for name, p := range r.providers {
		r.providers[name] = Meter(p, ledger)
	}
}

// Vendor identifies the wire protocol family of a provider.
type Vendor string

const (
	VendorOpenAI    Vendor = "openai"
	VendorAnthropic Vendor = "anthropic"
)

// Role identifies the author of a conversation message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ThinkingLevel controls reasoning budget/effort across vendors.
type ThinkingLevel string

const (
	ThinkingNone   ThinkingLevel = "none"
	ThinkingLow    ThinkingLevel = "low"
	ThinkingMedium ThinkingLevel = "medium"
	ThinkingHigh   ThinkingLevel = "high"
	ThinkingXHigh  ThinkingLevel = "xhigh"
	ThinkingMax    ThinkingLevel = "max"
)

// ThinkingBlock stores reasoning output alongside vendor provenance so
// cross-vendor model switching never sends invalid signatures upstream.
type ThinkingBlock struct {
	Vendor    Vendor `json:"vendor,omitempty"`
	Text      string `json:"text,omitempty"`
	Signature string `json:"signature,omitempty"`
	Redacted  bool   `json:"redacted,omitempty"`
}

// ToolCall represents a model request to execute a tool.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult represents the output returned to the model after executing a tool.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name,omitempty"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// ToolSpec defines a tool schema exposed to the LLM.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Message is the vendor-neutral conversation unit exchanged with providers.
type Message struct {
	Role        Role            `json:"role"`
	Content     string          `json:"content,omitempty"`
	Thinking    []ThinkingBlock `json:"thinking,omitempty"`
	ToolCalls   []ToolCall      `json:"tool_calls,omitempty"`
	ToolResults []ToolResult    `json:"tool_results,omitempty"`
}

// Usage captures ground-truth token accounting returned by upstream APIs.
type Usage struct {
	InputTokens      int  `json:"input_tokens"`
	OutputTokens     int  `json:"output_tokens"`
	ReasoningTokens  int  `json:"reasoning_tokens"`
	CacheReadTokens  int  `json:"cache_read_tokens"`
	CacheWriteTokens int  `json:"cache_write_tokens"`
	Estimated        bool `json:"estimated,omitempty"`
}

// Total returns combined input, output, and reasoning tokens.
func (u Usage) Total() int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// ChatRequest configures a single streaming inference call.
type ChatRequest struct {
	Purpose         string
	Turn            int64
	Model           string
	SystemPrefix    string // Cacheable static system prompt prefix
	SystemSuffix    string // Dynamic system prompt suffix (e.g., /pin context)
	Messages        []Message
	Tools           []ToolSpec
	ThinkingLevel   ThinkingLevel
	ThinkingProfile config.ThinkingProfile
	MaxTokens       int
	Temperature     *float64
	API             string // Optional explicit API selector (e.g. responses, chat_completions, messages)
	UseResponsesAPI bool   // Optional explicit override for OpenAI /v1/responses
}

// UnsupportedCapabilityError reports a requested provider/model capability
// that is not supported by the selected endpoint or model configuration.
type UnsupportedCapabilityError struct {
	Provider   string
	Model      string
	Capability string
	Detail     string
}

func (e *UnsupportedCapabilityError) Error() string {
	msg := fmt.Sprintf("unsupported capability %q for provider %q model %q", e.Capability, e.Provider, e.Model)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// StreamEventType discriminates incremental events emitted by ChatStream.
type StreamEventType string

const (
	EventThinkingDelta StreamEventType = "thinking_delta"
	EventThinkingDone  StreamEventType = "thinking_done"
	EventTextDelta     StreamEventType = "text_delta"
	EventToolCall      StreamEventType = "tool_call"
	EventToolPreparing StreamEventType = "tool_preparing"
	EventUsage         StreamEventType = "usage"
	EventDone          StreamEventType = "done"
	EventError         StreamEventType = "error"
)

// StreamEvent is a single normalized chunk emitted on the stream channel.
type StreamEvent struct {
	Type          StreamEventType
	Delta         string
	ThinkingBlock *ThinkingBlock
	ToolCall      *ToolCall
	Usage         *Usage
	StopReason    string
	Err           error
}

// Provider abstracts a streaming LLM backend.
type Provider interface {
	Name() string
	Vendor() Vendor
	ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
}

// ParseThinkingLevel normalizes user/config strings into a valid ThinkingLevel.
func ParseThinkingLevel(raw string) ThinkingLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "off", "0":
		return ThinkingNone
	case "low":
		return ThinkingLow
	case "medium", "med":
		return ThinkingMedium
	case "high":
		return ThinkingHigh
	case "xhigh", "extra_high", "extra-high":
		return ThinkingXHigh
	case "max", "maximum":
		return ThinkingMax
	default:
		return ThinkingNone
	}
}
