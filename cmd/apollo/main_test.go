package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type recordedRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

func (r recordedRequest) allContent() string {
	var b strings.Builder
	for _, m := range r.Messages {
		switch v := m.Content.(type) {
		case string:
			b.WriteString(v)
			b.WriteString("\n")
		}
	}
	return b.String()
}

type mockProviderServer struct {
	mu     sync.Mutex
	reqs   []recordedRequest
	reply  string
	server *httptest.Server
}

func newMockProviderServer(t *testing.T, reply string) *mockProviderServer {
	t.Helper()
	m := &mockProviderServer{reply: reply}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req recordedRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.mu.Lock()
		m.reqs = append(m.reqs, req)
		m.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, reply),
			`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}`,
		}
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockProviderServer) requests() []recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedRequest, len(m.reqs))
	copy(out, m.reqs)
	return out
}

func setupTestConfig(t *testing.T, serverURL string) string {
	t.Helper()
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	dir := filepath.Join(configHome, "apollo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{
  "provider": "mock",
  "model": "mock-model",
  "providers": {
    "mock": {"type": "openai", "base_url": %q, "api_key": "test-key"}
  }
}`, serverURL)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	return configHome
}

func TestHeadlessPromptPrintsFinalAnswerAndPersistsSession(t *testing.T) {
	srv := newMockProviderServer(t, "Hello world")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-p", "hello"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "Hello world" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if reqs[0].Model != "mock-model" {
		t.Fatalf("model = %q", reqs[0].Model)
	}
	if !strings.Contains(reqs[0].allContent(), "hello") {
		t.Fatalf("prompt missing from request: %q", reqs[0].allContent())
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 persisted session, got %d", len(sessions))
	}
	msgs, err := store.Messages(sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawUser, sawAssistant bool
	for _, msg := range msgs {
		if msg.Role == "user" && strings.Contains(msg.Content, "hello") {
			sawUser = true
		}
		if msg.Role == "assistant" && strings.Contains(msg.Content, "Hello world") {
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("expected persisted user/assistant messages, got %+v", msgs)
	}
}

func TestHeadlessPipeCombinesInstructionAndStdin(t *testing.T) {
	srv := newMockProviderServer(t, "analysis done")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-p", "analyze this error"},
		strings.NewReader("line1: boom\nline2: stack trace\n"), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	content := reqs[0].allContent()
	for _, want := range []string{"analyze this error", "Piped input:", "line1: boom", "line2: stack trace"} {
		if !strings.Contains(content, want) {
			t.Fatalf("request content missing %q: %q", want, content)
		}
	}
}

func TestHeadlessReadsPromptFromStdinWhenNoFlag(t *testing.T) {
	srv := newMockProviderServer(t, "ok")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), nil, strings.NewReader("explain this file\n"), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 || !strings.Contains(reqs[0].allContent(), "explain this file") {
		t.Fatalf("unexpected requests: %+v", reqs)
	}
}

func TestContinueResumesLatestSessionHistory(t *testing.T) {
	srv := newMockProviderServer(t, "reply")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-p", "first turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("first run failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--continue", "-p", "second turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("continue run failed: %s", stderr.String())
	}

	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	second := reqs[1].allContent()
	for _, want := range []string{"first turn", "reply", "second turn"} {
		if !strings.Contains(second, want) {
			t.Fatalf("continued request missing %q: %q", want, second)
		}
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected --continue to reuse 1 session, got %d", len(sessions))
	}
	msgs, err := store.Messages(sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) < 4 {
		t.Fatalf("expected 4 messages across 2 turns, got %+v", msgs)
	}
}

func TestSessionFlagResumesSpecificSession(t *testing.T) {
	srv := newMockProviderServer(t, "reply")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-p", "alpha turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("alpha run failed: %s", stderr.String())
	}
	if code := run(context.Background(), []string{"-p", "beta turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("beta run failed: %s", stderr.String())
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	var alphaID string
	for _, sess := range sessions {
		msgs, mErr := store.Messages(sess.ID)
		if mErr != nil {
			t.Fatal(mErr)
		}
		for _, msg := range msgs {
			if strings.Contains(msg.Content, "alpha turn") {
				alphaID = sess.ID
			}
		}
	}
	_ = store.Close()
	if alphaID == "" {
		t.Fatal("alpha session not found")
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--session", alphaID, "-p", "gamma turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("session run failed: %s", stderr.String())
	}
	reqs := srv.requests()
	last := reqs[len(reqs)-1].allContent()
	for _, want := range []string{"alpha turn", "gamma turn"} {
		if !strings.Contains(last, want) {
			t.Fatalf("resumed session request missing %q: %q", want, last)
		}
	}
	if strings.Contains(last, "beta turn") {
		t.Fatalf("resumed session leaked other session history: %q", last)
	}
}

func TestCLIValidationErrors(t *testing.T) {
	srv := newMockProviderServer(t, "unused")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--continue", "--session", "abc"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "cannot be used together") {
		t.Fatalf("expected conflict error, code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = run(context.Background(), []string{"--session", "missing-id", "-p", "hi"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "not found") {
		t.Fatalf("expected missing session error, code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = run(context.Background(), nil, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "no prompt") {
		t.Fatalf("expected missing prompt error, code=%d stderr=%q", code, stderr.String())
	}
}

func TestVersionAndHelpExitZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, strings.NewReader(""), true, &stdout, &stderr); code != 0 {
		t.Fatalf("version exit code %d", code)
	}
	if !strings.Contains(stdout.String(), "apollo "+version) {
		t.Fatalf("version output = %q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--help"}, strings.NewReader(""), true, &stdout, &stderr); code != 0 {
		t.Fatalf("help exit code %d", code)
	}
	if !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("help output missing usage: %q", stderr.String())
	}
}

func TestResolveActiveModelAutoSelectsSingleProviderAndModel(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["only"] = config.Provider{Type: "openai"}
	cfg.Models["only-model"] = config.ThinkingProfile{}
	pName, model, err := resolveActiveModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if pName != "only" || model != "only-model" {
		t.Fatalf("got provider=%q model=%q", pName, model)
	}

	cfg = config.Default()
	if _, _, err := resolveActiveModel(cfg); err == nil {
		t.Fatal("expected error for empty config")
	}
}

func TestFetchProviderModels(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request: %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"remote-model"}]}`))
	}))
	defer s.Close()
	got := fetchProviderModels(context.Background(), "", config.Provider{BaseURL: s.URL + "/v1", APIKey: "secret"})
	if len(got) != 1 || got[0] != "remote-model" {
		t.Fatalf("models=%v", got)
	}
}

func TestBuildModelOptionsSortedAndIncludesActive(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["tokenrouter"] = config.Provider{Type: "openai"}
	cfg.Models["stale-model"] = config.ThinkingProfile{}
	cfg.Models["cached-model"] = config.ThinkingProfile{}

	options := buildModelOptionsWithFetched(cfg, "tokenrouter", "active-model", []string{"remote-model", "remote-model"})
	want := []string{"remote-model"}
	if len(options) != len(want) {
		t.Fatalf("expected %d live model options, got %d: %+v", len(want), len(options), options)
	}
	for i, model := range want {
		if options[i].Model != model {
			t.Fatalf("option %d = %q, want %q", i, options[i].Model, model)
		}
	}

	options = buildModelOptionsWithFetched(cfg, "tokenrouter", "active-model", nil)
	want = []string{"active-model", "cached-model", "stale-model"}
	if len(options) != len(want) {
		t.Fatalf("expected %d fallback model options, got %d: %+v", len(want), len(options), options)
	}
	for i, model := range want {
		if options[i].Model != model {
			t.Fatalf("fallback option %d = %q, want %q", i, options[i].Model, model)
		}
	}
}

func TestBuildHeadlessPromptAndTitle(t *testing.T) {
	got, err := buildHeadlessPrompt("analyze", strings.NewReader("stack"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "analyze") || !strings.Contains(got, "stack") || !strings.Contains(got, "Piped input:") {
		t.Fatalf("prompt = %q", got)
	}
	if _, err := buildHeadlessPrompt("", strings.NewReader(""), false); err == nil {
		t.Fatal("expected error for empty prompt")
	}
	title := deriveSessionTitle("  \n  first   line   title\nsecond line")
	if title != "first line title" {
		t.Fatalf("title = %q", title)
	}
	long := deriveSessionTitle(strings.Repeat("x", 100))
	if len([]rune(long)) != sessionIDTitleMaxRunes {
		t.Fatalf("expected truncated rune length %d, got %d", sessionIDTitleMaxRunes, len([]rune(long)))
	}
}

type fakeTurnProvider struct {
	mu       sync.Mutex
	requests []provider.ChatRequest
	text     string
	calls    []provider.ToolCall
}

func (p *fakeTurnProvider) Name() string            { return "fake" }
func (p *fakeTurnProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }
func (p *fakeTurnProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	ch := make(chan provider.StreamEvent, 4)
	if p.text != "" {
		ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: p.text}
	}
	for i := range p.calls {
		call := p.calls[i]
		ch <- provider.StreamEvent{Type: provider.EventToolCall, ToolCall: &call}
	}
	close(ch)
	return ch, nil
}

func TestProviderBackedCompactionAndSubagentAdapters(t *testing.T) {
	fp := &fakeTurnProvider{
		text:  "summary text",
		calls: []provider.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}},
	}

	comp := providerCompactionCompleter{prov: fp, defaultModel: "default-model"}
	summary, err := comp.CompleteCompaction(context.Background(), "", "sys", "transcript")
	if err != nil {
		t.Fatal(err)
	}
	if summary != "summary text" {
		t.Fatalf("summary = %q", summary)
	}
	fp.mu.Lock()
	req := fp.requests[len(fp.requests)-1]
	fp.mu.Unlock()
	if req.Model != "default-model" || req.SystemPrefix != "sys" {
		t.Fatalf("unexpected compaction request: %+v", req)
	}

	runner := &providerSubagentRunner{prov: fp, defaultModel: "main-model"}
	resp, err := runner.RunTurn(context.Background(), tools.SubagentTurnRequest{
		Model:        "sub-model",
		SystemPrompt: "sub sys",
		Messages:     []provider.Message{{Role: provider.RoleUser, Content: "inspect"}},
		Tools:        []provider.ToolSpec{{Name: "read_file"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "summary text" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("unexpected subagent response: %+v", resp)
	}
	fp.mu.Lock()
	subReq := fp.requests[len(fp.requests)-1]
	fp.mu.Unlock()
	if subReq.Model != "sub-model" || subReq.SystemPrefix != "sub sys" || len(subReq.Tools) != 1 {
		t.Fatalf("unexpected subagent request: %+v", subReq)
	}
}

func TestAuxiliaryAdaptersFollowRouterSwitch(t *testing.T) {
	a, b := &fakeTurnProvider{text: "a"}, &fakeTurnProvider{text: "b"}
	router := provider.NewRouter(provider.ModelRef{Provider: "a", Model: "main-a"}, map[string]provider.Provider{"a": a, "b": b})
	comp := providerCompactionCompleter{router: router}
	runner := &providerSubagentRunner{router: router}
	ctx := context.Background()
	if _, err := comp.CompleteCompaction(ctx, "small", "sys", "history"); err != nil {
		t.Fatal(err)
	}
	if err := router.Set(provider.ModelRef{Provider: "b", Model: "main-b"}, b); err != nil {
		t.Fatal(err)
	}
	if text, err := comp.CompleteCompaction(ctx, "small", "sys", "history"); err != nil || text != "b" {
		t.Fatalf("compaction = %q, %v", text, err)
	}
	if resp, err := runner.RunTurn(ctx, tools.SubagentTurnRequest{Model: "worker"}); err != nil || resp.Text != "b" {
		t.Fatalf("subagent = %+v, %v", resp, err)
	}
	if resp, err := runner.RunTurn(ctx, tools.SubagentTurnRequest{Provider: "a", Model: "worker"}); err != nil || resp.Text != "a" {
		t.Fatalf("explicit provider = %+v, %v", resp, err)
	}
	if len(a.requests) != 2 || len(b.requests) != 2 || b.requests[0].Model != "small" || b.requests[1].Model != "worker" {
		t.Fatalf("requests a=%+v b=%+v", a.requests, b.requests)
	}
}

func TestHeadlessJSONOutputAndPermissionModes(t *testing.T) {
	srv := newMockProviderServer(t, "JSON reply")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "--mode", "plan", "-p", "hello"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d stderr=%q", code, stderr.String())
	}
	var result headlessJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON output %q: %v", stdout.String(), err)
	}
	if result.SessionID == "" || result.Model != "mock-model" || result.PermissionMode != "plan" || result.FinalText != "JSON reply" {
		t.Fatalf("unexpected JSON result: %+v", result)
	}
	if result.Error != "" || result.Canceled {
		t.Fatalf("unexpected JSON error state: %+v", result)
	}
	if result.Usage.InputTokens != 12 || result.Usage.OutputTokens != 3 {
		t.Fatalf("usage not reported: %+v", result.Usage)
	}

	// Config-level permission_mode is honored when no CLI override is supplied.
	cfgPath := filepath.Join(configHome, "apollo", "config.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(raw), `"provider": "mock",`, `"provider": "mock",
  "permission_mode": "yolo",`, 1)
	if err := os.WriteFile(cfgPath, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--json", "-p", "hello again"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d stderr=%q", code, stderr.String())
	}
	result = headlessJSONResult{}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON output %q: %v", stdout.String(), err)
	}
	if result.PermissionMode != "yolo" {
		t.Fatalf("config permission mode not applied: %+v", result)
	}

	// CLI override wins over config.
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--json", "--mode", "admin", "-p", "override"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("override exit code %d stderr=%q", code, stderr.String())
	}
	result = headlessJSONResult{}
	_ = json.Unmarshal(stdout.Bytes(), &result)
	if result.PermissionMode != "admin" {
		t.Fatalf("CLI mode did not override config: %+v", result)
	}

	// Invalid CLI mode is a usage error (exit 2) with no provider call.
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--mode", "bogus", "-p", "hi"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "invalid --mode") {
		t.Fatalf("expected usage error for invalid --mode, code=%d stderr=%q", code, stderr.String())
	}

	// Invalid config permission_mode is reported explicitly (exit 1).
	bad := strings.Replace(updated, `"permission_mode": "yolo"`, `"permission_mode": "not-a-mode"`, 1)
	if err := os.WriteFile(cfgPath, []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"-p", "hi"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "invalid permission_mode") {
		t.Fatalf("expected config permission error, code=%d stderr=%q", code, stderr.String())
	}
}

func TestHeadlessJSONReportsProviderErrors(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad request"}`))
	}))
	defer badSrv.Close()
	_ = setupTestConfig(t, badSrv.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "-p", "hello"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d stderr=%q", code, stderr.String())
	}
	var result headlessJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("expected JSON error result, stdout=%q err=%v", stdout.String(), err)
	}
	if result.Error == "" || result.SessionID == "" || result.FinalText != "" {
		t.Fatalf("unexpected JSON error result: %+v", result)
	}
}

func TestFetchProviderModelDetailsExtractsContextWindowMetadata(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"direct","context_length":200000},
			{"id":"nested","top_provider":{"context_length":1000000}},
			{"id":"string-context","max_model_len":"128k"},
			{"id":"none"}
		]}`))
	}))
	defer s.Close()
	infos := fetchProviderModelDetails(context.Background(), "", config.Provider{BaseURL: s.URL + "/v1"})
	if len(infos) != 4 {
		t.Fatalf("got %d models: %+v", len(infos), infos)
	}
	byID := make(map[string]int, len(infos))
	for _, m := range infos {
		byID[m.ID] = m.ContextWindow
	}
	want := map[string]int{"direct": 200000, "nested": 1000000, "string-context": 128000, "none": 0}
	for id, window := range want {
		if byID[id] != window {
			t.Errorf("model %q context window = %d, want %d", id, byID[id], window)
		}
	}
	cfg := config.Default()
	applyDetectedContextWindows(&cfg, infos)
	if cfg.EffectiveContextWindow("direct", 0) != 200000 {
		t.Fatalf("detected context window not applied: %+v", cfg.DetectedContextWindows)
	}
	if cfg.EffectiveContextWindow("missing", 0) != 128000 {
		t.Fatalf("missing model should fall back to 128000")
	}
}

func TestHeadlessVerificationFailureExitCodeAndJSON(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	configHome := setupTestConfig(t, "unused")
	configPath := filepath.Join(configHome, "apollo", "config.json")

	var requests int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		call := requests
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if call == 1 {
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"w1","function":{"name":"write_file","arguments":"{\"path\":\"out.txt\",\"content\":\"bad\"}"}}]}}]}`)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		} else {
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"work complete"}}]}`)
			fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":4}}`)
		}
		fmt.Fprintln(w, "data: [DONE]")
		fmt.Fprintln(w)
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()

	writeConfig := func(verifyCommands string, repairAttempts int) {
		t.Helper()
		cfg := fmt.Sprintf(`{
  "provider": "mock",
  "model": "mock-model",
  "permission_mode": "yolo",
  "verify_commands": [%s],
  "verify_repair_attempts": %d,
  "providers": {
    "mock": {"type": "openai", "base_url": %q, "api_key": "test-key"}
  }
}`, verifyCommands, repairAttempts, server.URL)
		if err := os.WriteFile(configPath, []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Failing configured verification: trusted execution without a TTY in
	// YOLO mode, non-zero exit, and structured JSON status.
	writeConfig(`"test -f out.txt && grep -q good out.txt"`, 0)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "-p", "write out.txt"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected exit 1 on verification failure, got %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	var result headlessJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON output %q: %v", stdout.String(), err)
	}
	if result.Status != "verification_failed" || result.Error == "" || !strings.Contains(result.Error, "verification failed") {
		t.Fatalf("unexpected failure JSON: %+v", result)
	}
	if result.Verification == nil || result.Verification.Passed || len(result.Verification.Commands) != 1 || result.Verification.Commands[0].Passed {
		t.Fatalf("unexpected verification JSON: %+v", result.Verification)
	}
	if !strings.Contains(result.FinalText, "work complete") || !strings.Contains(result.FinalText, "[failed]") {
		t.Fatalf("final text missing work/verification report: %q", result.FinalText)
	}

	// Plain headless failure also exits non-zero with a clear stderr message.
	writeConfig(`"false"`, 0)
	mu.Lock()
	requests = 0
	mu.Unlock()
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"-p", "write out.txt"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "verification failed") {
		t.Fatalf("expected plain failure exit 1, code=%d stderr=%q", code, stderr.String())
	}

	// Passing verification exits 0 and reports status ok.
	writeConfig(`"test -f out.txt"`, 0)
	mu.Lock()
	requests = 0
	mu.Unlock()
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--json", "-p", "write out.txt"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 on passing verification, code=%d stderr=%q", code, stderr.String())
	}
	result = headlessJSONResult{}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON output %q: %v", stdout.String(), err)
	}
	if result.Status != "ok" || result.Error != "" || result.Verification == nil || !result.Verification.Passed {
		t.Fatalf("unexpected success JSON: %+v", result)
	}
}
