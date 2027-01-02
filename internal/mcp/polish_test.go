package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func TestMCPHTTPSSEHandlesNotificationsAndExtractsResponse(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if req.Method == "tools/list" {
			call := listCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			notification, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"method":  "notifications/tools/list_changed",
			})
			desc := "version one"
			if call > 1 {
				desc = "version two"
			}
			response, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{"tools": []map[string]any{{
					"name": "echo", "description": desc,
					"inputSchema": map[string]any{"type": "object"},
				}}},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", notification)
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", response)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05"}
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			notification, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"method":  "notifications/message",
				"params":  map[string]any{"level": "info", "data": "working"},
			})
			response, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "pong"}},
				},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", notification)
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", response)
			return
		}
		resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	client := NewClient([]ServerConfig{{
		Name: "sse", Transport: TransportHTTP, URL: srv.URL, MaxDescLen: 200,
	}}, srv.Client())
	defer func() { _ = client.Close() }()

	first, err := client.ListTools(context.Background(), "sse")
	if err != nil || len(first) != 1 || first[0].Description != "version one" {
		t.Fatalf("first ListTools: %+v err=%v", first, err)
	}
	// The list_changed notification in the SSE response must invalidate the
	// cache, so the next call fetches the updated tool list.
	second, err := client.ListTools(context.Background(), "sse")
	if err != nil || len(second) != 1 || second[0].Description != "version two" {
		t.Fatalf("second ListTools: %+v err=%v", second, err)
	}
	if got := listCalls.Load(); got != 2 {
		t.Fatalf("tools/list calls = %d, want 2", got)
	}
	call, err := client.CallTool(context.Background(), "sse", "echo", json.RawMessage(`{}`))
	if err != nil || call.IsError || call.Content != "pong" {
		t.Fatalf("CallTool over SSE with notification: %+v err=%v", call, err)
	}
}

func TestBoundedStderrUnicodeSafe(t *testing.T) {
	var buf boundedRedactBuffer
	_, _ = buf.Write([]byte(strings.Repeat("日本語のstderr", 1000)))
	out := buf.String(nil)
	if !utf8.ValidString(out) {
		t.Fatalf("bounded stderr output is not valid UTF-8: %q", out)
	}
	if !strings.HasPrefix(out, "... [stderr truncated") {
		t.Fatalf("missing truncation notice: %q", out)
	}
}

func FuzzTruncateDescription(f *testing.F) {
	f.Add("日本語の説明", 20)
	f.Add("hello", 5)
	f.Fuzz(func(t *testing.T, desc string, maxChars int) {
		if maxChars < 0 || maxChars > 4096 || len(desc) > 20000 {
			return
		}
		got := truncateDescription(desc, maxChars)
		if !utf8.ValidString(got) {
			t.Fatalf("truncateDescription returned invalid UTF-8")
		}
		limit := maxChars
		if limit <= 0 {
			limit = 160
		}
		if utf8.RuneCountInString(got) > limit || len(got) > maxMCPDescriptionBytes {
			t.Fatalf("truncateDescription exceeded limits: runes=%d bytes=%d limit=%d", utf8.RuneCountInString(got), len(got), limit)
		}
	})
}

func FuzzExtractJSONPayloads(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	f.Add([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\"}\n\n"))
	f.Add([]byte("data: [DONE]\n\n"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1<<16 {
			return
		}
		for _, payload := range extractJSONPayloads(raw) {
			if len(payload) == 0 {
				t.Fatal("empty payload returned")
			}
		}
	})
}

func FuzzLimitSchemaBytes(f *testing.F) {
	f.Add([]byte(`{"type":"object","properties":{"a":{"type":"string"}}}`), 64)
	f.Add([]byte(`not-json`), 32)
	f.Fuzz(func(t *testing.T, raw []byte, maxBytes int) {
		if maxBytes < 16 || maxBytes > 4096 || len(raw) > 20000 {
			return
		}
		got := limitSchemaBytes(json.RawMessage(raw), maxBytes)
		if !json.Valid(got) || len(got) > maxBytes {
			t.Fatalf("limitSchemaBytes invalid/oversized: len=%d max=%d %s", len(got), maxBytes, got)
		}
	})
}
