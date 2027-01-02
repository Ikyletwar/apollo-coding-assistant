package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestStdioMCPHelperProcess acts as a minimal JSON-RPC 2.0 MCP server when
// invoked with APOLLO_MCP_HELPER=1 during unit tests.
func TestStdioMCPHelperProcess(t *testing.T) {
	if os.Getenv("APOLLO_MCP_HELPER") != "1" {
		return
	}

	reader := bufio.NewReader(os.Stdin)
	var writeMu sync.Mutex
	var listCalls atomic.Int32
	send := func(resp map[string]any) {
		encoded, _ := json.Marshal(resp)
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = os.Stdout.Write(append(encoded, '\n'))
	}

	type rpcRequest struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		go func(req rpcRequest) {
			var resp map[string]any
			switch req.Method {
			case "initialize":
				resp = map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"protocolVersion": "2024-11-05",
						"serverInfo":      map[string]any{"name": "mock-stdio", "version": "0.1"},
					},
				}
			case "tools/list":
				callNum := listCalls.Add(1)
				description := "Execute a read-only SQL query against the analytics warehouse with strict row limits and verbose documentation."
				if os.Getenv("APOLLO_MCP_NOTIFY_LIST") == "1" {
					if callNum == 1 {
						send(map[string]any{
							"jsonrpc": "2.0",
							"method":  "notifications/tools/list_changed",
						})
					} else {
						description = "Updated tool description after list_changed notification."
					}
				}
				resp = map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"tools": []map[string]any{
							{
								"name":        "query_db",
								"description": description,
								"inputSchema": map[string]any{
									"$schema":     "https://json-schema.org/draft/2020-12/schema",
									"title":       "QueryDBInput",
									"type":        "object",
									"description": "Verbose outer description",
									"properties": map[string]any{
										"sql": map[string]any{
											"type":        "string",
											"description": "Long SQL documentation that wastes context tokens",
											"minLength":   1,
											"maxLength":   5000,
											"examples":    []string{"SELECT 1"},
										},
										"limit": map[string]any{
											"type":    "integer",
											"default": 100,
											"minimum": 1,
											"maximum": 1000,
										},
									},
									"required": []string{"sql"},
								},
							},
						},
					},
				}
			case "tools/call":
				var params struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				}
				_ = json.Unmarshal(req.Params, &params)
				args := params.Arguments
				if kill, _ := args["kill"].(bool); kill {
					os.Exit(1)
				}
				if failStderr, _ := args["fail_stderr"].(bool); failStderr {
					fmt.Fprintf(os.Stderr, "mcp helper failed with secret=%s\n", os.Getenv("APOLLO_MCP_HELPER_SECRET"))
					os.Exit(1)
				}
				if ms, ok := args["sleep_ms"].(float64); ok && ms > 0 {
					time.Sleep(time.Duration(ms) * time.Millisecond)
				}
				text := `{"rows":42}`
				if tag, ok := args["tag"].(string); ok {
					text = "tag=" + tag
				}
				if over, _ := args["oversize"].(bool); over {
					text = strings.Repeat("x", 5*1024*1024)
				}
				resp = map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": text},
						},
					},
				}
			default:
				resp = map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"error":   map[string]any{"code": -32601, "message": "method not found"},
				}
			}
			send(resp)
		}(req)
	}
}

func TestMCPLazyLoadingAndStrippedSchemaStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	client := NewClient([]ServerConfig{
		{
			Name:       "warehouse",
			Transport:  TransportStdio,
			Command:    exe,
			Args:       []string{"-test.run=TestStdioMCPHelperProcess", "-test.v=false"},
			Env:        map[string]string{"APOLLO_MCP_HELPER": "1"},
			MaxDescLen: 40,
		},
	}, nil)
	defer func() { _ = client.Close() }()

	// Lazy loading: no session created prior to ListTools/CallTool.
	client.mu.RLock()
	activeSessions := len(client.sessions)
	client.mu.RUnlock()
	if activeSessions != 0 {
		t.Fatalf("expected 0 active sessions before first call, got %d", activeSessions)
	}

	tools, err := client.ListTools(context.Background(), "warehouse")
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}

	got := tools[0]
	if got.QualifiedName != "mcp__warehouse__query_db" {
		t.Fatalf("unexpected qualified name: %q", got.QualifiedName)
	}
	if len(got.Description) > 40 || !strings.HasSuffix(got.Description, "...") {
		t.Fatalf("expected truncated description <= 40 chars, got %q", got.Description)
	}

	schemaStr := string(got.StrippedSchema)
	for _, forbidden := range []string{"description", "title", "examples", "default", "$schema", "minLength", "maximum"} {
		if strings.Contains(schemaStr, `"`+forbidden+`"`) {
			t.Fatalf("stripped schema still contains %q: %s", forbidden, schemaStr)
		}
	}
	if !strings.Contains(schemaStr, `"required":["sql"]`) || !strings.Contains(schemaStr, `"type":"integer"`) {
		t.Fatalf("stripped schema lost structural constraints: %s", schemaStr)
	}

	callRes, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"sql":"SELECT 1"}`))
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if callRes.IsError || callRes.Content != `{"rows":42}` {
		t.Fatalf("unexpected CallTool result: %+v", callRes)
	}
}

func TestMCPHTTPTransportAndSSEPayload(t *testing.T) {
	var rpcCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-test" {
			t.Errorf("missing auth header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Mcp-Session-Id", "sess-http-1")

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
		rpcCalls.Add(1)

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05"}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{
						"name":        "ping_remote",
						"description": "Check remote health",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"host": map[string]any{"type": "string", "description": "target host"}}},
					},
				},
			}
		case "tools/call":
			// Return SSE-formatted data line to test Streamable HTTP extraction.
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "pong from http"}},
				},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
			return
		}

		resp, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	client := NewClient([]ServerConfig{
		{
			Name:      "remote",
			Transport: TransportHTTP,
			URL:       srv.URL,
			Headers:   map[string]string{"Authorization": "Bearer tok-test"},
		},
	}, srv.Client())
	defer func() { _ = client.Close() }()

	list, err := client.ListTools(context.Background(), "remote")
	if err != nil || len(list) != 1 || list[0].QualifiedName != "mcp__remote__ping_remote" {
		t.Fatalf("unexpected HTTP ListTools: list=%+v err=%v", list, err)
	}

	call, err := client.CallTool(context.Background(), "remote", "ping_remote", json.RawMessage(`{"host":"localhost"}`))
	if err != nil || call.IsError || call.Content != "pong from http" {
		t.Fatalf("unexpected HTTP CallTool: call=%+v err=%v", call, err)
	}
	if rpcCalls.Load() < 3 {
		t.Fatalf("expected initialize + tools/list + tools/call RPCs, got %d", rpcCalls.Load())
	}
}

func TestMCPConcurrentCancellationReconnectAndBounds(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient([]ServerConfig{
		{
			Name:              "warehouse",
			Transport:         TransportStdio,
			Command:           exe,
			Args:              []string{"-test.run=TestStdioMCPHelperProcess", "-test.v=false"},
			Env:               map[string]string{"APOLLO_MCP_HELPER": "1"},
			ConnectTimeoutSec: 3,
			TimeoutSec:        5,
		},
	}, nil)
	defer func() { _ = client.Close() }()

	if _, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"tag":"warm"}`)); err != nil {
		t.Fatalf("warmup call: %v", err)
	}

	// Concurrent requests must be routed to their own IDs even when responses
	// arrive out of order.
	type outcome struct {
		tag     string
		content string
		err     error
	}
	results := make(chan outcome, 3)
	var wg sync.WaitGroup
	for _, spec := range []struct {
		tag string
		ms  int
	}{
		{"slow", 200},
		{"fast1", 10},
		{"fast2", 30},
	} {
		wg.Add(1)
		go func(tag string, ms int) {
			defer wg.Done()
			args, _ := json.Marshal(map[string]any{"tag": tag, "sleep_ms": ms})
			res, err := client.CallTool(context.Background(), "warehouse", "query_db", args)
			results <- outcome{tag: tag, content: res.Content, err: err}
		}(spec.tag, spec.ms)
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != nil || r.content != "tag="+r.tag {
			t.Fatalf("out-of-order routing failed for %s: content=%q err=%v", r.tag, r.content, r.err)
		}
	}

	// Canceling one call must not tear down the shared session.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := client.CallTool(cancelCtx, "warehouse", "query_db", json.RawMessage(`{"tag":"canceled","sleep_ms":1000}`)); err == nil {
		t.Fatal("expected canceled call to fail")
	}
	res, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"tag":"after-cancel"}`))
	if err != nil || res.Content != "tag=after-cancel" {
		t.Fatalf("session did not survive cancellation: res=%+v err=%v", res, err)
	}

	// Server death invalidates and reconnects on the next explicit call.
	if _, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"kill":true}`)); err == nil {
		t.Fatal("expected call to die with server")
	}
	res, err = client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"tag":"after-death"}`))
	if err != nil || res.Content != "tag=after-death" {
		t.Fatalf("reconnect after server death failed: res=%+v err=%v", res, err)
	}

	// Oversized response lines are bounded and recoverable.
	if _, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"oversize":true}`)); err == nil {
		t.Fatal("expected oversized response to fail")
	}
	res, err = client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"tag":"after-oversize"}`))
	if err != nil || res.Content != "tag=after-oversize" {
		t.Fatalf("reconnect after oversized line failed: res=%+v err=%v", res, err)
	}
}

func TestMCPConnectTimeoutAndUnavailableServers(t *testing.T) {
	release := make(chan struct{})
	blocking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() {
		close(release)
		blocking.Close()
	}()

	slow := NewClient([]ServerConfig{{
		Name:              "slow",
		Transport:         TransportHTTP,
		URL:               blocking.URL,
		ConnectTimeoutSec: 1,
	}}, blocking.Client())
	defer func() { _ = slow.Close() }()

	start := time.Now()
	_, _, err := slow.ListToolsDetailed(context.Background(), "slow")
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "slow") {
		t.Fatalf("expected connect timeout error mentioning server, got %v", err)
	}
	if elapsed < 800*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("connect timeout elapsed=%v, want ~1s", elapsed)
	}

	missing := NewClient([]ServerConfig{
		{
			Name:      "missing",
			Transport: TransportStdio,
			Command:   filepath.Join(t.TempDir(), "does-not-exist"),
		},
		{
			Name:      "disabled",
			Transport: TransportStdio,
			Command:   "true",
			Disabled:  true,
		},
	}, nil)
	defer func() { _ = missing.Close() }()

	tools, warnings, err := missing.ListToolsDetailed(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "all MCP servers unavailable") {
		t.Fatalf("expected all-unavailable error, got err=%v tools=%v warnings=%v", err, tools, warnings)
	}
	if len(tools) != 0 || len(warnings) == 0 {
		t.Fatalf("expected warnings and no tools, tools=%v warnings=%v", tools, warnings)
	}
	if _, _, err := missing.ListToolsDetailed(context.Background(), "missing"); err == nil || !strings.Contains(err.Error(), `mcp server "missing"`) {
		t.Fatalf("expected explicit server error, got %v", err)
	}
	if _, _, err := missing.ListToolsDetailed(context.Background(), "disabled"); err == nil {
		t.Fatal("expected disabled server lookup error")
	}
}
