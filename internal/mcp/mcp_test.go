package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// TestStdioMCPHelperProcess acts as a minimal JSON-RPC 2.0 MCP server when
// invoked with APOLLO_MCP_HELPER=1 during unit tests.
func TestStdioMCPHelperProcess(t *testing.T) {
	if os.Getenv("APOLLO_MCP_HELPER") != "1" {
		return
	}

	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(0)
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		var resp map[string]any
		switch req.Method {
		case "initialize":
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo":    map[string]any{"name": "mock-stdio", "version": "0.1"},
				},
			}
		case "tools/list":
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "query_db",
							"description": "Execute a read-only SQL query against the analytics warehouse with strict row limits and verbose documentation.",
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
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": `{"rows":42}`},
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

		encoded, _ := json.Marshal(resp)
		_, _ = writer.Write(append(encoded, '\n'))
		_ = writer.Flush()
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
