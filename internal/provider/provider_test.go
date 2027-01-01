package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
)

func TestThinkingAutoDetectAndOverride(t *testing.T) {
	levels := DetectThinkingCapabilities("claude-sonnet-4-20250514", config.ThinkingProfile{})
	if len(levels) != 5 || levels[len(levels)-1] != ThinkingMax {
		t.Fatalf("unexpected claude thinking levels: %v", levels)
	}

	for _, model := range []string{"anthropic/claude-opus-5.6", "claude-sonnet-5", "claude-haiku-5", "claude-5"} {
		got := DetectThinkingCapabilities(model, config.ThinkingProfile{})
		if len(got) != 5 || got[len(got)-1] != ThinkingMax {
			t.Errorf("%s: unexpected thinking levels: %v", model, got)
		}
	}

	oLevels := DetectThinkingCapabilities("o3-mini", config.ThinkingProfile{})
	if len(oLevels) != 5 || oLevels[len(oLevels)-1] != ThinkingXHigh {
		t.Fatalf("unexpected o3 thinking levels: %v", oLevels)
	}

	override := config.ThinkingProfile{
		ThinkingLevels:  []string{"none", "low"},
		ReasoningEffort: "low",
		BudgetTokens:    1024,
	}
	res := ResolveThinking("claude-sonnet-4-20250514", ThinkingMax, override)
	if !res.Supported || res.Level != ThinkingLow || res.ReasoningEffort != "low" {
		t.Fatalf("expected clamped override to low, got %+v", res)
	}
}

func TestCrossVendorThinkingNormalization(t *testing.T) {
	history := []Message{
		{Role: RoleUser, Content: "Solve X"},
		{
			Role:    RoleAssistant,
			Content: "Answer is 42",
			Thinking: []ThinkingBlock{
				{Vendor: VendorOpenAI, Text: "Step 1: compute 6*7"},
			},
		},
	}

	forAnthropic := NormalizeMessagesForVendor(history, VendorAnthropic)
	if len(forAnthropic[1].Thinking) != 0 {
		t.Fatalf("expected foreign thinking blocks stripped for Anthropic, got %+v", forAnthropic[1].Thinking)
	}
	if forAnthropic[1].Content != "Answer is 42" {
		t.Fatalf("unexpected Anthropic content: %q", forAnthropic[1].Content)
	}

	anthHistory := []Message{
		{
			Role:    RoleAssistant,
			Content: "Done",
			Thinking: []ThinkingBlock{
				{Vendor: VendorAnthropic, Text: "Checked edge cases", Signature: "sig_abc123"},
			},
		},
	}
	forOpenAI := NormalizeMessagesForVendor(anthHistory, VendorOpenAI)
	if len(forOpenAI[0].Thinking) != 0 {
		t.Fatalf("expected Anthropic block removed from OpenAI native thinking slice")
	}
	if forOpenAI[0].Content != "Done" {
		t.Fatalf("expected assistant content preserved for OpenAI, got %q", forOpenAI[0].Content)
	}

	sameVendor := NormalizeMessagesForVendor(anthHistory, VendorAnthropic)
	if len(sameVendor[0].Thinking) != 1 || sameVendor[0].Thinking[0].Signature != "sig_abc123" {
		t.Fatalf("expected native Anthropic block preserved, got %+v", sameVendor[0].Thinking)
	}
}

func TestOpenAIChatAndResponsesStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		switch r.URL.Path {
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["reasoning_effort"] != "high" {
				t.Errorf("expected reasoning_effort=high, got %v", body["reasoning_effort"])
			}
			chunks := []string{
				`data: {"choices":[{"delta":{"reasoning_content":"Thinking..."}}]}`,
				`data: {"choices":[{"delta":{"content":"Hello "}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"go.mod\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":15}}}`,
				`data: [DONE]`,
			}
			for _, c := range chunks {
				fmt.Fprintln(w, c)
				fmt.Fprintln(w)
				if flusher != nil {
					flusher.Flush()
				}
			}

		case "/v1/responses":
			chunks := []string{
				`data: {"type":"response.reasoning_summary_text.delta","delta":"Plan step"}`,
				`data: {"type":"response.output_text.delta","delta":"Codex reply"}`,
				`data: {"type":"response.output_item.done","item":{"type":"function_call","call_id":"fc_1","name":"glob","arguments":"{\"pattern\":\"*.go\"}"}}`,
				`data: {"type":"response.completed","response":{"usage":{"input_tokens":50,"output_tokens":20}}}`,
			}
			for _, c := range chunks {
				fmt.Fprintln(w, c)
				fmt.Fprintln(w)
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewOpenAIProvider("openai", srv.URL+"/v1", "test-key", srv.Client())

	ch, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "o3",
		SystemPrefix:  "System rules",
		Messages:      []Message{{Role: RoleUser, Content: "Hi"}},
		ThinkingLevel: ThinkingHigh,
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotText strings.Builder
	var gotTool *ToolCall
	var gotUsage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventError:
			t.Fatalf("unexpected stream error: %v", ev.Err)
		case EventTextDelta:
			gotText.WriteString(ev.Delta)
		case EventToolCall:
			gotTool = ev.ToolCall
		case EventUsage:
			gotUsage = ev.Usage
		}
	}
	if gotText.String() != "Hello " {
		t.Fatalf("got text %q", gotText.String())
	}
	if gotTool == nil || gotTool.ID != "call_1" || gotTool.Name != "read_file" || string(gotTool.Arguments) != `{"path":"go.mod"}` {
		t.Fatalf("unexpected tool call: %+v", gotTool)
	}
	if gotUsage == nil || gotUsage.InputTokens != 40 || gotUsage.CacheReadTokens != 60 || gotUsage.OutputTokens != 25 || gotUsage.ReasoningTokens != 15 {
		t.Fatalf("unexpected usage normalization: %+v", gotUsage)
	}

	ch2, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "gpt-5-codex",
		Messages:      []Message{{Role: RoleUser, Content: "List go files"}},
		ThinkingLevel: ThinkingMedium,
	})
	if err != nil {
		t.Fatal(err)
	}
	var respText string
	var respTool *ToolCall
	for ev := range ch2 {
		if ev.Type == EventError {
			t.Fatalf("responses error: %v", ev.Err)
		}
		if ev.Type == EventTextDelta {
			respText += ev.Delta
		}
		if ev.Type == EventToolCall {
			respTool = ev.ToolCall
		}
	}
	if respText != "Codex reply" || respTool == nil || respTool.Name != "glob" {
		t.Fatalf("unexpected responses result: text=%q tool=%+v", respText, respTool)
	}
}

func TestAnthropicExtendedThinkingAndPromptCaching(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "anth-key" || r.Header.Get("anthropic-version") != anthropicAPIVersion {
			t.Errorf("missing anthropic auth/version headers")
		}
		var wire map[string]any
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Fatal(err)
		}
		sys, _ := wire["system"].([]any)
		if len(sys) != 2 {
			t.Fatalf("expected 2 system blocks (prefix+suffix), got %d", len(sys))
		}
		firstSys := sys[0].(map[string]any)
		if firstSys["cache_control"] == nil {
			t.Fatalf("expected cache_control on static system prefix")
		}
		secondSys := sys[1].(map[string]any)
		if secondSys["cache_control"] != nil {
			t.Fatalf("dynamic suffix must not have cache_control")
		}
		thinkingCfg, _ := wire["thinking"].(map[string]any)
		if thinkingCfg == nil || thinkingCfg["type"] != "enabled" {
			t.Fatalf("expected extended thinking enabled, got %v", wire["thinking"])
		}

		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`data: {"type":"message_start","message":{"usage":{"input_tokens":120,"cache_read_input_tokens":800,"cache_creation_input_tokens":50}}}`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Deep thought"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_xyz"}}`,
			`data: {"type":"content_block_stop","index":0}`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Final answer"}}`,
			`data: {"type":"content_block_stop","index":1}`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":35}}`,
			`data: {"type":"message_stop"}`,
		}
		for _, e := range events {
			fmt.Fprintln(w, e)
			fmt.Fprintln(w)
		}
	}))
	defer srv.Close()

	p := NewAnthropicProvider("anthropic", srv.URL+"/v1", "anth-key", srv.Client())
	ch, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "claude-sonnet-4-20250514",
		SystemPrefix:  "Static AGENT.md instructions",
		SystemSuffix:  "Pinned note 1",
		Messages:      []Message{{Role: RoleUser, Content: "Explain"}},
		ThinkingLevel: ThinkingMedium,
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotBlock *ThinkingBlock
	var gotText string
	var gotUsage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventError:
			t.Fatalf("unexpected error: %v", ev.Err)
		case EventThinkingDone:
			gotBlock = ev.ThinkingBlock
		case EventTextDelta:
			gotText += ev.Delta
		case EventUsage:
			gotUsage = ev.Usage
		}
	}

	if gotBlock == nil || gotBlock.Text != "Deep thought" || gotBlock.Signature != "sig_xyz" || gotBlock.Vendor != VendorAnthropic {
		t.Fatalf("unexpected thinking block: %+v", gotBlock)
	}
	if gotText != "Final answer" {
		t.Fatalf("got text %q", gotText)
	}
	if gotUsage == nil || gotUsage.InputTokens != 120 || gotUsage.CacheReadTokens != 800 || gotUsage.CacheWriteTokens != 50 || gotUsage.OutputTokens != 35 {
		t.Fatalf("unexpected anthropic usage: %+v", gotUsage)
	}
}

func TestExponentialBackoffRetryAndHybridTokens(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Recovered!"}}]}`)
		fmt.Fprintln(w)
		fmt.Fprintln(w, `data: [DONE]`)
		fmt.Fprintln(w)
	}))
	defer srv.Close()

	p := NewOpenAIProvider("openai", srv.URL+"/v1", "k", srv.Client())
	p.retry = RetryPolicy{MaxRetries: 3, BaseDelay: 5 * time.Millisecond, MaxDelay: 20 * time.Millisecond}

	req := ChatRequest{
		Model:        "gpt-4o",
		SystemPrefix: "Be concise",
		Messages:     []Message{{Role: RoleUser, Content: "Ping"}},
	}
	ch, err := p.ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("expected retry recovery, got err: %v", err)
	}
	var out string
	for ev := range ch {
		if ev.Type == EventTextDelta {
			out += ev.Delta
		}
	}
	if out != "Recovered!" || attempts.Load() != 3 {
		t.Fatalf("unexpected retry outcome: attempts=%d out=%q", attempts.Load(), out)
	}

	var counter HybridTokenCounter
	u := counter.Record(req, out, "", nil)
	if !u.Estimated || u.InputTokens <= 0 || u.OutputTokens <= 0 {
		t.Fatalf("expected estimated token fallback, got %+v", u)
	}
}

func TestModelCapabilitiesSelectionAndMaxTokenResolution(t *testing.T) {
	caps := ResolveModelCapabilities("m", config.ThinkingProfile{
		ContextWindow:   64000,
		MaxOutputTokens: 2048,
		API:             "responses",
	}, 128000, 4096)
	if caps.ContextWindow != 64000 || caps.MaxOutputTokens != 2048 || caps.API != "responses" || !caps.SupportsTools || !caps.SupportsStream {
		t.Fatalf("unexpected explicit capabilities: %+v", caps)
	}
	fallback := ResolveModelCapabilities("m", config.ThinkingProfile{}, 32000, 1024)
	if fallback.ContextWindow != 32000 || fallback.MaxOutputTokens != 1024 {
		t.Fatalf("unexpected fallback capabilities: %+v", fallback)
	}
	disabled := false
	off := ResolveModelCapabilities("m", config.ThinkingProfile{SupportsTools: &disabled, SupportsStreaming: &disabled}, 0, 0)
	if off.SupportsTools || off.SupportsStream || off.ContextWindow != 128000 {
		t.Fatalf("unexpected disabled capabilities: %+v", off)
	}

	var gotMax atomic.Int64
	var gotPath atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["max_tokens"].(float64); ok {
			gotMax.Store(int64(v))
		} else if v, ok := body["max_output_tokens"].(float64); ok {
			gotMax.Store(int64(v))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if r.URL.Path == "/v1/responses" {
			fmt.Fprintln(w, `data: {"type":"response.output_text.delta","delta":"ok"}`)
			fmt.Fprintln(w)
			fmt.Fprintln(w, `data: {"type":"response.completed","response":{}}`)
			fmt.Fprintln(w)
			return
		}
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`)
		fmt.Fprintln(w)
		fmt.Fprintln(w, `data: [DONE]`)
		fmt.Fprintln(w)
	}))
	defer srv.Close()

	p := NewOpenAIProvider("openai", srv.URL+"/v1", "k", srv.Client())
	req := ChatRequest{
		Model:           "gpt-4o",
		Messages:        []Message{{Role: RoleUser, Content: "hi"}},
		MaxTokens:       1000,
		ThinkingProfile: config.ThinkingProfile{MaxOutputTokens: 123},
	}
	ch, err := p.ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	for range ch {
	}
	if gotMax.Load() != 123 || gotPath.Load() != "/v1/chat/completions" {
		t.Fatalf("chat request max=%d path=%v", gotMax.Load(), gotPath.Load())
	}

	// A model cap also applies when the request has no explicit maximum.
	gotMax.Store(0)
	req.MaxTokens = 0
	ch, err = p.ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("ChatStream without explicit maximum: %v", err)
	}
	for range ch {
	}
	if gotMax.Load() != 123 {
		t.Fatalf("chat request without explicit maximum: got %d", gotMax.Load())
	}

	// Explicit responses API selection must route accordingly and honor output cap.
	gotMax.Store(0)
	req.API = "responses"
	req.ThinkingProfile.MaxOutputTokens = 77
	ch, err = p.ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("responses ChatStream: %v", err)
	}
	for range ch {
	}
	if gotPath.Load() != "/v1/responses" || gotMax.Load() != 77 {
		t.Fatalf("responses request path=%v max=%d", gotPath.Load(), gotMax.Load())
	}

	// Unsupported API/capabilities must produce typed errors before network I/O.
	for _, tc := range []struct {
		name string
		req  ChatRequest
		cap  string
	}{
		{"wrong api", ChatRequest{Model: "gpt-4o", API: "messages"}, "api"},
		{"no streaming", ChatRequest{Model: "gpt-4o", ThinkingProfile: config.ThinkingProfile{SupportsStreaming: &disabled}}, "streaming"},
		{"no tools", ChatRequest{Model: "gpt-4o", Tools: []ToolSpec{{Name: "t"}}, ThinkingProfile: config.ThinkingProfile{SupportsTools: &disabled}}, "tools"},
	} {
		if _, err := p.ChatStream(context.Background(), tc.req); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		} else {
			var uce *UnsupportedCapabilityError
			if !errors.As(err, &uce) || uce.Capability != tc.cap {
				t.Fatalf("%s: expected UnsupportedCapabilityError(%s), got %v", tc.name, tc.cap, err)
			}
		}
	}

	// Anthropic adapter resolves max_tokens from the model profile too.
	var anthMax atomic.Int64
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["max_tokens"].(float64); ok {
			anthMax.Store(int64(v))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
	}))
	defer anthSrv.Close()
	ap := NewAnthropicProvider("anthropic", anthSrv.URL+"/v1", "k", anthSrv.Client())
	anthReq := ChatRequest{
		Model:           "claude-sonnet",
		Messages:        []Message{{Role: RoleUser, Content: "hi"}},
		MaxTokens:       4000,
		ThinkingProfile: config.ThinkingProfile{MaxOutputTokens: 321, API: "messages"},
	}
	ach, err := ap.ChatStream(context.Background(), anthReq)
	if err != nil {
		t.Fatalf("anthropic ChatStream: %v", err)
	}
	for range ach {
	}
	if anthMax.Load() != 321 {
		t.Fatalf("anthropic max_tokens=%d want 321", anthMax.Load())
	}
	if _, err := ap.ChatStream(context.Background(), ChatRequest{Model: "claude", API: "responses"}); err == nil {
		t.Fatal("expected anthropic unsupported api error")
	} else {
		var uce *UnsupportedCapabilityError
		if !errors.As(err, &uce) || uce.Capability != "api" {
			t.Fatalf("expected api capability error, got %v", err)
		}
	}
}
