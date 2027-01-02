package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// OpenAIProvider implements streaming for OpenAI-compatible APIs
// (/v1/chat/completions and /v1/responses).
type OpenAIProvider struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
	retry   RetryPolicy
}

// NewOpenAIProvider creates an OpenAI-compatible provider adapter.
func NewOpenAIProvider(name, baseURL, apiKey string, client *http.Client) *OpenAIProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if client == nil {
		client = newHTTPClient(config.Provider{})
	}
	return &OpenAIProvider{
		name:    name,
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  client,
		retry:   DefaultRetryPolicy(),
	}
}

func (p *OpenAIProvider) Name() string   { return p.name }
func (p *OpenAIProvider) Vendor() Vendor { return VendorOpenAI }

// ChatStream executes a streaming request via /v1/responses (when requested,
// configured, or required by model) or /v1/chat/completions. Explicit API
// selection in req.API or the model profile takes precedence and is validated;
// unsupported API families return UnsupportedCapabilityError.
func (p *OpenAIProvider) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if err := validateCommonRequest(p, req); err != nil {
		return nil, err
	}
	api, err := p.resolveAPI(req)
	if err != nil {
		return nil, err
	}
	switch api {
	case "responses":
		return p.streamResponses(ctx, req)
	default:
		return p.streamChatCompletions(ctx, req)
	}
}

func (p *OpenAIProvider) resolveAPI(req ChatRequest) (string, error) {
	explicit := strings.TrimSpace(req.API)
	if explicit == "" {
		explicit = strings.TrimSpace(req.ThinkingProfile.API)
	}
	if explicit != "" {
		switch strings.ToLower(explicit) {
		case "responses", "response", "v1/responses", "/responses", "openai-responses", "openai_responses":
			return "responses", nil
		case "chat", "chat_completions", "chat-completions", "chatcompletions", "v1/chat/completions", "/chat/completions", "completions":
			return "chat", nil
		case "messages", "anthropic", "anthropic-messages", "/messages", "v1/messages":
			return "", &UnsupportedCapabilityError{
				Provider:   p.name,
				Model:      req.Model,
				Capability: "api",
				Detail:     fmt.Sprintf("API %q is not supported by the OpenAI-compatible adapter", explicit),
			}
		default:
			return "", &UnsupportedCapabilityError{
				Provider:   p.name,
				Model:      req.Model,
				Capability: "api",
				Detail:     fmt.Sprintf("unknown OpenAI-compatible API selector %q", explicit),
			}
		}
	}
	if req.UseResponsesAPI || shouldUseResponsesEndpoint(req.Model) {
		return "responses", nil
	}
	return "chat", nil
}

func shouldUseResponsesEndpoint(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "codex") || strings.Contains(m, "responses")
}

type openAIChatRequest struct {
	Model               string              `json:"model"`
	Messages            []openAIChatMessage `json:"messages"`
	Tools               []openAIChatTool    `json:"tools,omitempty"`
	Stream              bool                `json:"stream"`
	StreamOptions       *openAIStreamOpts   `json:"stream_options,omitempty"`
	MaxTokens           int                 `json:"max_tokens,omitempty"`
	MaxCompletionTokens int                 `json:"max_completion_tokens,omitempty"`
	Temperature         *float64            `json:"temperature,omitempty"`
	ReasoningEffort     string              `json:"reasoning_effort,omitempty"`
}

type openAIStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIChatMessage struct {
	Role       string               `json:"role"`
	Content    any                  `json:"content,omitempty"`
	ToolCalls  []openAIChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string               `json:"tool_call_id,omitempty"`
}

type openAIChatToolCall struct {
	Index    *int               `json:"index,omitempty"`
	ID       string             `json:"id,omitempty"`
	Type     string             `json:"type,omitempty"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type openAIChatTool struct {
	Type     string               `json:"type"`
	Function openAIChatToolSchema `json:"function"`
}

type openAIChatToolSchema struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (p *OpenAIProvider) streamChatCompletions(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	normalized := NormalizeMessagesForVendor(req.Messages, VendorOpenAI)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var wireMsgs []openAIChatMessage
	sys := combineSystemPrompt(req.SystemPrefix, req.SystemSuffix)
	if sys != "" {
		wireMsgs = append(wireMsgs, openAIChatMessage{Role: "system", Content: sys})
	}

	for _, m := range normalized {
		switch m.Role {
		case RoleSystem:
			if strings.TrimSpace(m.Content) != "" {
				wireMsgs = append(wireMsgs, openAIChatMessage{Role: "system", Content: m.Content})
			}
		case RoleUser:
			wireMsgs = append(wireMsgs, openAIChatMessage{Role: "user", Content: m.Content})
		case RoleAssistant:
			msg := openAIChatMessage{Role: "assistant"}
			if m.Content != "" {
				msg.Content = m.Content
			}
			for _, tc := range m.ToolCalls {
				args := string(tc.Arguments)
				if args == "" {
					args = "{}"
				}
				msg.ToolCalls = append(msg.ToolCalls, openAIChatToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openAIFunctionCall{
						Name:      tc.Name,
						Arguments: args,
					},
				})
			}
			wireMsgs = append(wireMsgs, msg)
		case RoleTool:
			for _, tr := range m.ToolResults {
				wireMsgs = append(wireMsgs, openAIChatMessage{
					Role:       "tool",
					ToolCallID: tr.ToolCallID,
					Content:    tr.Content,
				})
			}
		}
	}

	var wireTools []openAIChatTool
	for _, t := range req.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		wireTools = append(wireTools, openAIChatTool{
			Type: "function",
			Function: openAIChatToolSchema{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}

	payload := openAIChatRequest{
		Model:         req.Model,
		Messages:      wireMsgs,
		Tools:         wireTools,
		Stream:        true,
		StreamOptions: &openAIStreamOpts{IncludeUsage: true},
		MaxTokens:     resolvedMaxTokens(req, 0),
		Temperature:   req.Temperature,
	}
	if thinking.Supported && thinking.Level != ThinkingNone && thinking.ReasoningEffort != "" {
		payload.ReasoningEffort = thinking.ReasoningEffort
	}
	field := req.ThinkingProfile.MaxTokensField
	if field != "" && field != "max_tokens" && field != "max_completion_tokens" {
		return nil, fmt.Errorf("unsupported max_tokens_field %q", field)
	}
	base, _ := url.Parse(p.baseURL)
	model := strings.ToLower(req.Model)
	reasoningModel := strings.HasPrefix(model, "o1") || strings.HasPrefix(model, "o3") || strings.HasPrefix(model, "o4") || strings.HasPrefix(model, "gpt-5")
	if field == "max_completion_tokens" || (field == "" && base != nil && base.Hostname() == "api.openai.com" && reasoningModel) {
		payload.MaxCompletionTokens, payload.MaxTokens = payload.MaxTokens, 0
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openai chat request: %w", err)
	}

	endpoint := p.baseURL + "/chat/completions"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if p.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readChatCompletionsSSE(ctx, resp.Body, out)
	return out, nil
}

type openAIChatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string               `json:"content"`
			ReasoningContent string               `json:"reasoning_content"`
			Reasoning        string               `json:"reasoning"`
			ToolCalls        []openAIChatToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
}

func (p *OpenAIProvider) readChatCompletionsSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	type pendingTool struct {
		id   string
		name string
		args strings.Builder
	}
	pendingTools := make(map[int]*pendingTool)
	var toolOrder []int
	var thinkingBuf strings.Builder
	stopReason := ""
	sawDone := false
	sawFinish := false

	flushThinking := func() {
		if thinkingBuf.Len() > 0 {
			tb := ThinkingBlock{Vendor: VendorOpenAI, Text: thinkingBuf.String()}
			thinkingBuf.Reset()
			sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
		}
	}

	flushTools := func() {
		for _, idx := range toolOrder {
			pt := pendingTools[idx]
			rawArgs := strings.TrimSpace(pt.args.String())
			if rawArgs == "" {
				rawArgs = "{}"
			}
			tc := ToolCall{ID: pt.id, Name: pt.name, Arguments: json.RawMessage(rawArgs)}
			sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
		}
		pendingTools = make(map[int]*pendingTool)
		toolOrder = nil
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			flushThinking()
			flushTools()
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
			return
		}

		var chunk openAIChatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode openai chunk: %w", err)})
			return
		}

		if chunk.Usage != nil {
			u := Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				u.CacheReadTokens = chunk.Usage.PromptTokensDetails.CachedTokens
				if u.InputTokens >= u.CacheReadTokens {
					u.InputTokens -= u.CacheReadTokens
				}
			}
			if chunk.Usage.CompletionTokensDetails != nil {
				u.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
				if u.OutputTokens >= u.ReasoningTokens {
					u.OutputTokens -= u.ReasoningTokens
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &u})
		}

		for _, choice := range chunk.Choices {
			reasonDelta := choice.Delta.ReasoningContent
			if reasonDelta == "" {
				reasonDelta = choice.Delta.Reasoning
			}
			if reasonDelta != "" {
				thinkingBuf.WriteString(reasonDelta)
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: reasonDelta})
			}
			if choice.Delta.Content != "" {
				flushThinking()
				sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: choice.Delta.Content})
			}
			for _, tc := range choice.Delta.ToolCalls {
				flushThinking()
				idx := 0
				if tc.Index != nil {
					idx = *tc.Index
				}
				pt, exists := pendingTools[idx]
				if !exists {
					pt = &pendingTool{}
					pendingTools[idx] = pt
					toolOrder = append(toolOrder, idx)
					sendEvent(ctx, out, StreamEvent{Type: EventToolPreparing})
				}
				if tc.ID != "" {
					pt.id = tc.ID
				}
				if tc.Function.Name != "" {
					pt.name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					pt.args.WriteString(tc.Function.Arguments)
				}
			}
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
				sawFinish = true
			}
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		flushThinking()
		flushTools()
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read openai stream: %w", err)})
		return
	}
	if ctx.Err() != nil {
		return
	}
	flushThinking()
	flushTools()
	if !sawDone && !sawFinish {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("openai stream ended before completion: %w", io.ErrUnexpectedEOF)})
		return
	}
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
}

type openAIResponsesRequest struct {
	Model        string         `json:"model"`
	Instructions string         `json:"instructions,omitempty"`
	Input        []any          `json:"input"`
	Tools        []any          `json:"tools,omitempty"`
	Stream       bool           `json:"stream"`
	Reasoning    map[string]any `json:"reasoning,omitempty"`
	MaxTokens    int            `json:"max_output_tokens,omitempty"`
}

func (p *OpenAIProvider) streamResponses(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	normalized := NormalizeMessagesForVendor(req.Messages, VendorOpenAI)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var inputItems []any
	for _, m := range normalized {
		switch m.Role {
		case RoleUser:
			inputItems = append(inputItems, map[string]any{
				"role":    "user",
				"content": m.Content,
			})
		case RoleAssistant:
			if m.Content != "" {
				inputItems = append(inputItems, map[string]any{
					"role":    "assistant",
					"content": m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				args := string(tc.Arguments)
				if args == "" {
					args = "{}"
				}
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      tc.Name,
					"arguments": args,
				})
			}
		case RoleTool:
			for _, tr := range m.ToolResults {
				inputItems = append(inputItems, map[string]any{
					"type":    "function_call_output",
					"call_id": tr.ToolCallID,
					"output":  tr.Content,
				})
			}
		}
	}

	var tools []any
	for _, t := range req.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tools = append(tools, map[string]any{
			"type":        "function",
			"name":        t.Name,
			"description": t.Description,
			"parameters":  params,
		})
	}

	wire := openAIResponsesRequest{
		Model:        req.Model,
		Instructions: combineSystemPrompt(req.SystemPrefix, req.SystemSuffix),
		Input:        inputItems,
		Tools:        tools,
		Stream:       true,
		MaxTokens:    resolvedMaxTokens(req, 0),
	}
	if thinking.Supported && thinking.Level != ThinkingNone && thinking.ReasoningEffort != "" {
		wire.Reasoning = map[string]any{
			"effort":  thinking.ReasoningEffort,
			"summary": "auto",
		}
	}

	bodyBytes, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("marshal openai responses request: %w", err)
	}

	endpoint := p.baseURL + "/responses"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if p.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readResponsesSSE(ctx, resp.Body, out)
	return out, nil
}

func (p *OpenAIProvider) readResponsesSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var thinkingBuf strings.Builder
	flushThinking := func() {
		if thinkingBuf.Len() > 0 {
			tb := ThinkingBlock{Vendor: VendorOpenAI, Text: thinkingBuf.String()}
			thinkingBuf.Reset()
			sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
		}
	}
	sawCompleted := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawCompleted = true
			flushThinking()
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
			return
		}

		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode responses chunk: %w", err)})
			return
		}
		evType, _ := ev["type"].(string)
		switch evType {
		case "response.reasoning_summary_text.delta":
			if delta, _ := ev["delta"].(string); delta != "" {
				thinkingBuf.WriteString(delta)
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: delta})
			}
		case "response.output_text.delta":
			flushThinking()
			if delta, _ := ev["delta"].(string); delta != "" {
				sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: delta})
			}
		case "response.output_item.done":
			item, _ := ev["item"].(map[string]any)
			if item != nil && item["type"] == "function_call" {
				flushThinking()
				callID, _ := item["call_id"].(string)
				name, _ := item["name"].(string)
				args, _ := item["arguments"].(string)
				if args == "" {
					args = "{}"
				}
				tc := ToolCall{ID: callID, Name: name, Arguments: json.RawMessage(args)}
				sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
			}
		case "response.completed":
			sawCompleted = true
			flushThinking()
			if respObj, _ := ev["response"].(map[string]any); respObj != nil {
				if usageMap, _ := respObj["usage"].(map[string]any); usageMap != nil {
					u := Usage{
						InputTokens:  intFromMap(usageMap, "input_tokens"),
						OutputTokens: intFromMap(usageMap, "output_tokens"),
					}
					if inDet, _ := usageMap["input_tokens_details"].(map[string]any); inDet != nil {
						u.CacheReadTokens = intFromMap(inDet, "cached_tokens")
						if u.InputTokens >= u.CacheReadTokens {
							u.InputTokens -= u.CacheReadTokens
						}
					}
					if outDet, _ := usageMap["output_tokens_details"].(map[string]any); outDet != nil {
						u.ReasoningTokens = intFromMap(outDet, "reasoning_tokens")
						if u.OutputTokens >= u.ReasoningTokens {
							u.OutputTokens -= u.ReasoningTokens
						}
					}
					sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &u})
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
			return
		case "response.incomplete":
			sawCompleted = true
			flushThinking()
			stop := "incomplete"
			if respObj, _ := ev["response"].(map[string]any); respObj != nil {
				if details, _ := respObj["incomplete_details"].(map[string]any); details != nil {
					if reason, _ := details["reason"].(string); reason != "" {
						stop = reason
					}
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stop})
			return
		case "response.failed", "error":
			msg, _ := ev["message"].(string)
			if msg == "" {
				if respObj, _ := ev["response"].(map[string]any); respObj != nil {
					if errObj, _ := respObj["error"].(map[string]any); errObj != nil {
						if m, _ := errObj["message"].(string); m != "" {
							msg = m
						}
					}
				}
			}
			if msg == "" {
				msg = "upstream responses error"
			}
			flushThinking()
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("%s", msg)})
			return
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		flushThinking()
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read responses stream: %w", err)})
		return
	}
	if ctx.Err() != nil {
		return
	}
	flushThinking()
	if !sawCompleted {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("responses stream ended before completion: %w", io.ErrUnexpectedEOF)})
		return
	}
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
}

func combineSystemPrompt(prefix, suffix string) string {
	p := strings.TrimSpace(prefix)
	s := strings.TrimSpace(suffix)
	switch {
	case p != "" && s != "":
		return p + "\n\n" + s
	case p != "":
		return p
	default:
		return s
	}
}

func sendEvent(ctx context.Context, out chan<- StreamEvent, ev StreamEvent) {
	select {
	case <-ctx.Done():
	case out <- ev:
	}
}

func intFromMap(m map[string]any, key string) int {
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return 0
}
