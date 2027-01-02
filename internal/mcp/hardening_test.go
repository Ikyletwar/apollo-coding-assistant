package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func TestBuildMCPEnvironmentMinimalAndScrubbed(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-provider-secret")
	t.Setenv("ANTHROPIC_API_KEY", "sk-anthropic-secret")
	t.Setenv("SOME_VENDOR_TOKEN", "vendor-secret")
	t.Setenv("APOLLO_MCP_VISIBLE", "visible-value")
	t.Setenv("LANG", "sk-secret-lang-value")

	env := buildMCPEnvironment(ServerConfig{
		Name:      "helper",
		Transport: TransportStdio,
		PassEnv:   []string{"APOLLO_MCP_VISIBLE", "SOME_VENDOR_TOKEN"},
		Env:       map[string]string{"APOLLO_MCP_HELPER": "1", "EXPLICIT_VALUE": "yes"},
	}, []string{"sk-secret-lang-value"})
	got := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			got[key] = value
		}
	}
	for _, forbidden := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "SOME_VENDOR_TOKEN", "LANG"} {
		if _, ok := got[forbidden]; ok {
			t.Fatalf("sensitive/inherited variable %s leaked into MCP env: %v", forbidden, got)
		}
	}
	if got["APOLLO_MCP_VISIBLE"] != "visible-value" || got["EXPLICIT_VALUE"] != "yes" || got["APOLLO_MCP_HELPER"] != "1" {
		t.Fatalf("explicit/pass env missing: %v", got)
	}
}

func TestMCPListChangedNotificationInvalidatesCache(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient([]ServerConfig{{
		Name:       "notify",
		Transport:  TransportStdio,
		Command:    exe,
		Args:       []string{"-test.run=TestStdioMCPHelperProcess", "-test.v=false"},
		Env:        map[string]string{"APOLLO_MCP_HELPER": "1", "APOLLO_MCP_NOTIFY_LIST": "1"},
		MaxDescLen: 200,
	}}, nil)
	defer func() { _ = client.Close() }()

	first, err := client.ListTools(context.Background(), "notify")
	if err != nil || len(first) != 1 {
		t.Fatalf("first ListTools: %+v err=%v", first, err)
	}
	if !strings.Contains(first[0].Description, "Execute a read-only") {
		t.Fatalf("unexpected first description: %q", first[0].Description)
	}
	second, err := client.ListTools(context.Background(), "notify")
	if err != nil || len(second) != 1 {
		t.Fatalf("second ListTools: %+v err=%v", second, err)
	}
	if !strings.Contains(second[0].Description, "Updated tool description") {
		t.Fatalf("tools/list_changed notification did not invalidate cache: %q", second[0].Description)
	}
}

func TestMCPSchemaToolCountAndDescriptionCaps(t *testing.T) {
	hugeProps := make(map[string]any, 200)
	for i := 0; i < 200; i++ {
		hugeProps[fmt.Sprintf("property_%03d", i)] = map[string]any{"type": "string"}
	}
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
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05"}
		case "tools/list":
			listCalls.Add(1)
			result = map[string]any{"tools": []map[string]any{
				{"name": "malformed", "description": strings.Repeat("日本語", 100), "inputSchema": "not-an-object"},
				{"name": "huge", "description": "huge", "inputSchema": map[string]any{"type": "object", "properties": hugeProps, "required": []string{"property_000"}}},
				{"name": "overflow", "description": "should be capped", "inputSchema": map[string]any{"type": "object"}},
			}}
		}
		resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	client := NewClient([]ServerConfig{{
		Name:           "capped",
		Transport:      TransportHTTP,
		URL:            srv.URL,
		MaxTools:       2,
		MaxSchemaBytes: 256,
		MaxDescLen:     20,
		Trusted:        true,
		AllowedTools:   []string{"malformed"},
	}}, srv.Client())
	defer func() { _ = client.Close() }()

	tools, err := client.ListTools(context.Background(), "capped")
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 {
		t.Fatalf("expected per-server tool cap 2, got %d", len(tools))
	}
	if !tools[0].Trusted || !tools[1].Trusted {
		t.Fatalf("server trust not propagated: %+v", tools)
	}
	for _, tool := range tools {
		if len(tool.StrippedSchema) > 256 || !json.Valid(tool.StrippedSchema) {
			t.Fatalf("tool %s schema not capped/valid: len=%d schema=%s", tool.Name, len(tool.StrippedSchema), tool.StrippedSchema)
		}
		if !utf8.ValidString(tool.Description) || utf8.RuneCountInString(tool.Description) > 20 {
			t.Fatalf("tool %s description not UTF-8/len safe: %q", tool.Name, tool.Description)
		}
	}
	// Cached calls must not re-query tools/list within the TTL.
	if _, err := client.ListTools(context.Background(), "capped"); err != nil {
		t.Fatal(err)
	}
	if listCalls.Load() != 1 {
		t.Fatalf("expected cached tools/list (1 call), got %d", listCalls.Load())
	}

	client.SetMaxTotalTools(1)
	// Force a fresh session/snapshot to exercise aggregate capping across calls.
	client.mu.RLock()
	sess := client.sessions["capped"]
	client.mu.RUnlock()
	if sess != nil {
		sess.invalidateToolsCache()
	}
	all, warnings, err := client.ListToolsDetailed(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || len(warnings) == 0 {
		t.Fatalf("aggregate tool cap not enforced: tools=%d warnings=%v", len(all), warnings)
	}
}

func TestMCPStderrBoundedAndRedacted(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "sk-mcp-stderr-secret-value"
	client := NewClient([]ServerConfig{{
		Name:      "stderr",
		Transport: TransportStdio,
		Command:   exe,
		Args:      []string{"-test.run=TestStdioMCPHelperProcess", "-test.v=false"},
		Env: map[string]string{
			"APOLLO_MCP_HELPER":        "1",
			"APOLLO_MCP_HELPER_SECRET": secret,
		},
	}}, nil)
	client.SetSecretEnvValues([]string{secret})
	defer func() { _ = client.Close() }()

	_, err = client.CallTool(context.Background(), "stderr", "query_db", json.RawMessage(`{"fail_stderr":true}`))
	if err == nil {
		t.Fatal("expected failed call after helper stderr exit")
	}
	if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("stderr error not redacted: %v", err)
	}
	tail := client.Stderr("stderr")
	if tail == "" || strings.Contains(tail, secret) || !strings.Contains(tail, "[REDACTED]") {
		t.Fatalf("stderr tail not captured/redacted: %q", tail)
	}
}

func TestLimitSchemaBytesMalformedAndTinyCap(t *testing.T) {
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{not json`),
		json.RawMessage(`null`),
		json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}}}`),
		json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"]}`),
	} {
		for _, cap := range []int{16, 50, 200} {
			out := limitSchemaBytes(raw, cap)
			if !json.Valid(out) || len(out) > cap {
				t.Fatalf("limitSchemaBytes(%s, %d) = %s (valid=%v)", raw, cap, out, json.Valid(out))
			}
		}
	}
}
