package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

const anthropicAPIVersion = "2023-06-01"

// AnthropicProvider implements streaming for Anthropic's /v1/messages API
// with Extended Thinking and Prompt Caching support.
type AnthropicProvider struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
	retry   RetryPolicy
}

// NewAnthropicProvider creates an Anthropic Messages API adapter.
func NewAnthropicProvider(name, baseURL, apiKey string, client *http.Client) *AnthropicProvider {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com/v1"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if client == nil {
		client = newHTTPClient(config.Provider{})
	}
	return &AnthropicProvider{
		name:    name,
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  client,
		retry:   DefaultRetryPolicy(),
	}
}

func (p *AnthropicProvider) Name() string   { return p.name }
func (p *AnthropicProvider) Vendor() Vendor { return VendorAnthropic }

var _ config.ThinkingProfile

type anthropicCacheControl struct {
	Type string `json:"type"`
}

type anthropicSystemBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicContentBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text,omitempty"`
	Thinking     string                 `json:"thinking,omitempty"`
	Signature    string                 `json:"signature,omitempty"`
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name,omitempty"`
	Input        json.RawMessage        `json:"input,omitempty"`
	ToolUseID    string                 `json:"tool_use_id,omitempty"`
	Content      string                 `json:"content,omitempty"`
	IsError      bool                   `json:"is_error,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicTool struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequest struct {
	Model       string                   `json:"model"`
	MaxTokens   int                      `json:"max_tokens"`
	System      []anthropicSystemBlock   `json:"system,omitempty"`
	Messages    []anthropicMessage       `json:"messages"`
	Tools       []anthropicTool          `json:"tools,omitempty"`
	Thinking    *anthropicThinkingConfig `json:"thinking,omitempty"`
	Temperature *float64                 `json:"temperature,omitempty"`
	Stream      bool                     `json:"stream"`
}

// ChatStream sends a streaming request to Anthropic /v1/messages. Explicit
// API selectors other than Anthropic's messages API are rejected with
// UnsupportedCapabilityError so misconfiguration never silently hits the
// wrong endpoint.
func (p *AnthropicProvider) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if err := validateCommonRequest(p, req); err != nil {
		return nil, err
	}
	api := strings.TrimSpace(req.API)
	if api == "" {
		api = strings.TrimSpace(req.ThinkingProfile.API)
	}
	if req.UseResponsesAPI {
		return nil, &UnsupportedCapabilityError{Provider: p.name, Model: req.Model, Capability: "api", Detail: "Anthropic adapter does not support the OpenAI responses API"}
	}
	if api != "" {
		switch strings.ToLower(api) {
		case "messages", "messages_api", "anthropic_messages", "/messages", "v1/messages", "anthropic":
			// supported
		default:
			return nil, &UnsupportedCapabilityError{Provider: p.name, Model: req.Model, Capability: "api", Detail: fmt.Sprintf("API %q is not supported by the Anthropic adapter", api)}
		}
	}
	normalized := NormalizeMessagesForVendor(req.Messages, VendorAnthropic)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var sysBlocks []anthropicSystemBlock
	if prefix := strings.TrimSpace(req.SystemPrefix); prefix != "" {
		sysBlocks = append(sysBlocks, anthropicSystemBlock{
			Type:         "text",
			Text:         prefix,
			CacheControl: &anthropicCacheControl{Type: "ephemeral"},
		})
	}
	if suffix := strings.TrimSpace(req.SystemSuffix); suffix != "" {
		sysBlocks = append(sysBlocks, anthropicSystemBlock{
			Type: "text",
			Text: suffix,
		})
	}

	var wireMsgs []anthropicMessage
	for _, m := range normalized {
		switch m.Role {
		case RoleUser:
			if strings.TrimSpace(m.Content) != "" {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role: "user",
					Content: []anthropicContentBlock{
						{Type: "text", Text: m.Content},
					},
				})
			}
		case RoleAssistant:
			var blocks []anthropicContentBlock
			for _, tb := range m.Thinking {
				if tb.Vendor == VendorAnthropic && tb.Signature != "" {
					blocks = append(blocks, anthropicContentBlock{
						Type:      "thinking",
						Thinking:  tb.Text,
						Signature: tb.Signature,
					})
				}
			}
			if m.Content != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type: "text",
					Text: m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				in := tc.Arguments
				if len(in) == 0 {
					in = json.RawMessage(`{}`)
				}
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Name,
					Input: in,
				})
			}
			if len(blocks) > 0 {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role:    "assistant",
					Content: blocks,
				})
			}
		case RoleTool:
			var blocks []anthropicContentBlock
			for _, tr := range m.ToolResults {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: tr.ToolCallID,
					Content:   tr.Content,
					IsError:   tr.IsError,
				})
			}
			if len(blocks) > 0 {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role:    "user",
					Content: blocks,
				})
			}
		}
	}

	// Mark the second-to-last user turn with cache_control to cache conversation history.
	if len(wireMsgs) >= 2 {
		for i := len(wireMsgs) - 2; i >= 0; i-- {
			if wireMsgs[i].Role == "user" && len(wireMsgs[i].Content) > 0 {
				lastIdx := len(wireMsgs[i].Content) - 1
				wireMsgs[i].Content[lastIdx].CacheControl = &anthropicCacheControl{Type: "ephemeral"}
				break
			}
		}
	}

	var wireTools []anthropicTool
	for i, t := range req.Tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tool := anthropicTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		}
		if i == len(req.Tools)-1 {
			tool.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
		}
		wireTools = append(wireTools, tool)
	}

	maxTokens := resolvedMaxTokens(req, 8192)

	wire := anthropicRequest{
		Model:       req.Model,
		MaxTokens:   maxTokens,
		System:      sysBlocks,
		Messages:    wireMsgs,
		Tools:       wireTools,
		Temperature: req.Temperature,
		Stream:      true,
	}

	if thinking.Supported && thinking.Level != ThinkingNone && thinking.BudgetTokens > 0 {
		if wire.MaxTokens <= 1024 {
			return nil, fmt.Errorf("Anthropic extended thinking requires max_tokens greater than 1024; got %d", wire.MaxTokens)
		}
		wire.Thinking = &anthropicThinkingConfig{
			Type:         "enabled",
			BudgetTokens: min(max(1024, thinking.BudgetTokens), wire.MaxTokens-1),
		}
		// Anthropic requires temperature to be unset (or 1) when extended thinking is active.
		wire.Temperature = nil
	}

	bodyBytes, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	endpoint := p.baseURL + "/messages"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("anthropic-version", anthropicAPIVersion)
		if p.apiKey != "" {
			httpReq.Header.Set("x-api-key", p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readAnthropicSSE(ctx, resp.Body, out)
	return out, nil
}

func (p *AnthropicProvider) readAnthropicSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	type activeBlock struct {
		blockType string
		id        string
		name      string
		text      strings.Builder
		signature strings.Builder
		inputJSON strings.Builder
	}
	blocks := make(map[int]*activeBlock)
	var usage Usage
	stopReason := ""
	sawMessageStop := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}

		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode anthropic event: %w", err)})
			return
		}

		evType, _ := ev["type"].(string)
		switch evType {
		case "message_start":
			if msgObj, _ := ev["message"].(map[string]any); msgObj != nil {
				if uMap, _ := msgObj["usage"].(map[string]any); uMap != nil {
					usage.InputTokens += intFromMap(uMap, "input_tokens")
					usage.CacheReadTokens += intFromMap(uMap, "cache_read_input_tokens")
					usage.CacheWriteTokens += intFromMap(uMap, "cache_creation_input_tokens")
				}
			}

		case "content_block_start":
			idx := intFromMap(ev, "index")
			cb, _ := ev["content_block"].(map[string]any)
			if cb != nil {
				bType, _ := cb["type"].(string)
				id, _ := cb["id"].(string)
				name, _ := cb["name"].(string)
				blocks[idx] = &activeBlock{
					blockType: bType,
					id:        id,
					name:      name,
				}
			}

		case "content_block_delta":
			idx := intFromMap(ev, "index")
			ab := blocks[idx]
			delta, _ := ev["delta"].(map[string]any)
			if ab == nil || delta == nil {
				continue
			}
			dType, _ := delta["type"].(string)
			switch dType {
			case "thinking_delta":
				if chunk, _ := delta["thinking"].(string); chunk != "" {
					ab.text.WriteString(chunk)
					sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: chunk})
				}
			case "signature_delta":
				if sig, _ := delta["signature"].(string); sig != "" {
					ab.signature.WriteString(sig)
				}
			case "text_delta":
				if chunk, _ := delta["text"].(string); chunk != "" {
					ab.text.WriteString(chunk)
					sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: chunk})
				}
			case "input_json_delta":
				if part, _ := delta["partial_json"].(string); part != "" {
					ab.inputJSON.WriteString(part)
				}
			}

		case "content_block_stop":
			idx := intFromMap(ev, "index")
			ab := blocks[idx]
			if ab == nil {
				continue
			}
			switch ab.blockType {
			case "thinking":
				tb := ThinkingBlock{
					Vendor:    VendorAnthropic,
					Text:      ab.text.String(),
					Signature: ab.signature.String(),
				}
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
			case "tool_use":
				raw := strings.TrimSpace(ab.inputJSON.String())
				if raw == "" {
					raw = "{}"
				}
				tc := ToolCall{
					ID:        ab.id,
					Name:      ab.name,
					Arguments: json.RawMessage(raw),
				}
				sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
			}
			delete(blocks, idx)

		case "message_delta":
			if delta, _ := ev["delta"].(map[string]any); delta != nil {
				if sr, _ := delta["stop_reason"].(string); sr != "" {
					stopReason = sr
				}
			}
			if uMap, _ := ev["usage"].(map[string]any); uMap != nil {
				usage.OutputTokens += intFromMap(uMap, "output_tokens")
			}

		case "message_stop":
			sawMessageStop = true
			uCopy := usage
			sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &uCopy})
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
			return

		case "error":
			errMsg := "anthropic stream error"
			if errObj, _ := ev["error"].(map[string]any); errObj != nil {
				if m, _ := errObj["message"].(string); m != "" {
					errMsg = m
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("%s", errMsg)})
			return
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read anthropic stream: %w", err)})
		return
	}
	if ctx.Err() != nil {
		return
	}
	uCopy := usage
	sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &uCopy})
	if !sawMessageStop {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("anthropic stream ended before message_stop: %w", io.ErrUnexpectedEOF)})
		return
	}
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
}
