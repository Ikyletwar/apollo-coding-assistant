package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	defaultMCPProtocolVersion = "2024-11-05"
	maxMCPResponseBytes         = 4 * 1024 * 1024
)

// DefaultClient implements Client with per-server lazy initialization,
// concurrency-safe JSON-RPC framing over stdio or HTTP, and schema stripping
// to minimize prompt token overhead.
type DefaultClient struct {
	mu         sync.RWMutex
	configs    map[string]ServerConfig
	order      []string
	sessions   map[string]*serverSession
	httpClient *http.Client
}

// NewClient constructs a lazy MCP client from server configurations.
// No subprocesses are started or network calls made until ListTools or CallTool.
func NewClient(configs []ServerConfig, httpClient *http.Client) *DefaultClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	c := &DefaultClient{
		configs:    make(map[string]ServerConfig, len(configs)),
		sessions:   make(map[string]*serverSession, len(configs)),
		httpClient: httpClient,
	}
	for _, cfg := range configs {
		name := strings.TrimSpace(cfg.Name)
		if name == "" || cfg.Disabled {
			continue
		}
		cfg.Name = name
		if cfg.Transport == "" {
			if strings.TrimSpace(cfg.Command) != "" {
				cfg.Transport = TransportStdio
			} else if strings.TrimSpace(cfg.URL) != "" {
				cfg.Transport = TransportHTTP
			}
		}
		if _, exists := c.configs[name]; !exists {
			c.order = append(c.order, name)
		}
		c.configs[name] = cfg
	}
	return c
}

// QualifyToolName formats a canonical namespace for an MCP tool.
func QualifyToolName(serverName, toolName string) string {
	return "mcp__" + sanitizeIdent(serverName) + "__" + sanitizeIdent(toolName)
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "item"
	}
	return out
}

// ListTools lazily connects and fetches tool summaries from enabled servers.
func (c *DefaultClient) ListTools(ctx context.Context, serverName string) ([]ToolSummary, error) {
	targets, err := c.selectServers(serverName)
	if err != nil {
		return nil, err
	}

	var all []ToolSummary
	for _, cfg := range targets {
		sess, err := c.ensureSession(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", cfg.Name, err)
		}
		summaries, err := sess.listTools(ctx)
		if err != nil {
			return nil, fmt.Errorf("mcp server %q list tools: %w", cfg.Name, err)
		}
		all = append(all, summaries...)
	}
	return all, nil
}

// CallTool lazily connects to serverName and invokes toolName with arguments.
func (c *DefaultClient) CallTool(ctx context.Context, serverName, toolName string, arguments json.RawMessage) (CallResult, error) {
	name := strings.TrimSpace(serverName)
	if name == "" {
		return CallResult{}, fmt.Errorf("mcp server name is required")
	}
	tName := strings.TrimSpace(toolName)
	if tName == "" {
		return CallResult{}, fmt.Errorf("mcp tool name is required")
	}

	c.mu.RLock()
	cfg, ok := c.configs[name]
	c.mu.RUnlock()
	if !ok {
		return CallResult{}, fmt.Errorf("mcp server %q is not configured or disabled", name)
	}

	sess, err := c.ensureSession(ctx, cfg)
	if err != nil {
		return CallResult{}, fmt.Errorf("mcp server %q: %w", name, err)
	}
	return sess.callTool(ctx, tName, arguments)
}

// Close closes all active MCP server sessions cleanly.
func (c *DefaultClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var firstErr error
	for name, sess := range c.sessions {
		if err := sess.close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("close mcp %q: %w", name, err)
		}
		delete(c.sessions, name)
	}
	return firstErr
}

func (c *DefaultClient) selectServers(serverName string) ([]ServerConfig, error) {
	target := strings.TrimSpace(serverName)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if target != "" {
		cfg, ok := c.configs[target]
		if !ok {
			return nil, fmt.Errorf("mcp server %q is not configured or disabled", target)
		}
		return []ServerConfig{cfg}, nil
	}

	out := make([]ServerConfig, 0, len(c.order))
	for _, k := range c.order {
		if cfg, ok := c.configs[k]; ok {
			out = append(out, cfg)
		}
	}
	return out, nil
}

func (c *DefaultClient) ensureSession(ctx context.Context, cfg ServerConfig) (*serverSession, error) {
	c.mu.RLock()
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.RUnlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.Unlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	sess := newServerSession(cfg, c.httpClient)
	c.sessions[cfg.Name] = sess
	c.mu.Unlock()

	if err := sess.ensureInitialized(ctx); err != nil {
		return nil, err
	}
	return sess, nil
}

type serverSession struct {
	cfg        ServerConfig
	httpClient *http.Client

	initOnce sync.Once
	initErr  error

	ioMu       sync.Mutex
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdoutLine *bufio.Reader
	nextID     atomic.Int64
	sessionID  string // HTTP MCP session header if provided

	toolsMu     sync.Mutex
	cachedTools []ToolSummary
}

func newServerSession(cfg ServerConfig, httpClient *http.Client) *serverSession {
	return &serverSession{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

func (s *serverSession) ensureInitialized(ctx context.Context) error {
	s.initOnce.Do(func() {
		s.initErr = s.initialize(ctx)
	})
	return s.initErr
}

func (s *serverSession) initialize(ctx context.Context) error {
	switch s.cfg.Transport {
	case TransportStdio:
		if strings.TrimSpace(s.cfg.Command) == "" {
			return fmt.Errorf("stdio transport requires command")
		}
		cmd := exec.Command(s.cfg.Command, s.cfg.Args...)
		if strings.TrimSpace(s.cfg.Dir) != "" {
			cmd.Dir = s.cfg.Dir
		}
		if len(s.cfg.Env) > 0 {
			env := os.Environ()
			for k, v := range s.cfg.Env {
				env = append(env, k+"="+v)
			}
			cmd.Env = env
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("stdin pipe: %w", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			return fmt.Errorf("stdout pipe: %w", err)
		}
		cmd.Stderr = io.Discard

		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			_ = stdout.Close()
			return fmt.Errorf("start stdio server: %w", err)
		}

		s.ioMu.Lock()
		s.cmd = cmd
		s.stdin = stdin
		s.stdoutLine = bufio.NewReader(stdout)
		s.ioMu.Unlock()

	case TransportHTTP:
		if strings.TrimSpace(s.cfg.URL) == "" {
			return fmt.Errorf("http transport requires url")
		}
	default:
		return fmt.Errorf("unsupported mcp transport %q", s.cfg.Transport)
	}

	initParams := map[string]any{
		"protocolVersion": defaultMCPProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "apollo",
			"version": "1.0.0",
		},
	}
	if _, err := s.rpcCall(ctx, "initialize", initParams); err != nil {
		_ = s.close()
		return fmt.Errorf("initialize handshake: %w", err)
	}
	// Best-effort initialized notification (ignored if server rejects notifications).
	_ = s.rpcNotify(ctx, "notifications/initialized", map[string]any{})
	return nil
}

func (s *serverSession) listTools(ctx context.Context) ([]ToolSummary, error) {
	s.toolsMu.Lock()
	if s.cachedTools != nil {
		out := append([]ToolSummary(nil), s.cachedTools...)
		s.toolsMu.Unlock()
		return out, nil
	}
	s.toolsMu.Unlock()

	rawResult, err := s.rpcCall(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}

	var payload struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rawResult, &payload); err != nil {
		return nil, fmt.Errorf("decode tools/list result: %w", err)
	}

	maxDesc := s.cfg.effectiveMaxDesc()
	summaries := make([]ToolSummary, 0, len(payload.Tools))
	for _, t := range payload.Tools {
		tName := strings.TrimSpace(t.Name)
		if tName == "" {
			continue
		}
		summaries = append(summaries, ToolSummary{
			Server:         s.cfg.Name,
			Name:           tName,
			QualifiedName:  QualifyToolName(s.cfg.Name, tName),
			Description:    truncateDescription(t.Description, maxDesc),
			StrippedSchema: StripSchema(t.InputSchema),
		})
	}

	s.toolsMu.Lock()
	s.cachedTools = append([]ToolSummary(nil), summaries...)
	s.toolsMu.Unlock()

	return summaries, nil
}

func (s *serverSession) callTool(ctx context.Context, toolName string, arguments json.RawMessage) (CallResult, error) {
	argsAny := map[string]any{}
	if len(bytes.TrimSpace(arguments)) > 0 {
		if err := json.Unmarshal(arguments, &argsAny); err != nil {
			return CallResult{}, fmt.Errorf("invalid tool arguments JSON: %w", err)
		}
	}

	rawResult, err := s.rpcCall(ctx, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": argsAny,
	})
	if err != nil {
		return CallResult{}, err
	}

	var parsed struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			URI  string `json:"uri"`
			Data string `json:"data"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rawResult, &parsed); err != nil {
		// Fallback to raw JSON string if server returns non-array content.
		return CallResult{
			Content: string(rawResult),
		}, nil
	}

	var parts []string
	for _, item := range parsed.Content {
		switch {
		case item.Text != "":
			parts = append(parts, item.Text)
		case item.URI != "":
			parts = append(parts, fmt.Sprintf("[%s] %s", item.Type, item.URI))
		case item.Data != "":
			parts = append(parts, fmt.Sprintf("[%s data: %d bytes]", item.Type, len(item.Data)))
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		text = "(empty MCP response)"
	}
	return CallResult{
		Content: text,
		IsError: parsed.IsError,
	}, nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

func (s *serverSession) rpcCall(ctx context.Context, method string, params any) (json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, s.cfg.effectiveTimeout())
	defer cancel()

	id := s.nextID.Add(1)
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}

	switch s.cfg.Transport {
	case TransportStdio:
		return s.rpcStdio(callCtx, id, reqObj)
	case TransportHTTP:
		return s.rpcHTTP(callCtx, reqObj)
	default:
		return nil, fmt.Errorf("unsupported transport %q", s.cfg.Transport)
	}
}

func (s *serverSession) rpcNotify(ctx context.Context, method string, params any) error {
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	switch s.cfg.Transport {
	case TransportStdio:
		s.ioMu.Lock()
		defer s.ioMu.Unlock()
		if s.stdin == nil {
			return nil
		}
		line, err := json.Marshal(reqObj)
		if err != nil {
			return err
		}
		_, err = s.stdin.Write(append(line, '\n'))
		return err
	case TransportHTTP:
		_, _ = s.rpcHTTP(ctx, reqObj)
		return nil
	default:
		return nil
	}
}

func (s *serverSession) rpcStdio(ctx context.Context, expectedID int64, reqObj map[string]any) (json.RawMessage, error) {
	line, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	if s.stdin == nil || s.stdoutLine == nil {
		return nil, fmt.Errorf("stdio session not open")
	}
	if _, err := s.stdin.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("write stdio request: %w", err)
	}

	type readOutcome struct {
		line string
		err  error
	}

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ch := make(chan readOutcome, 1)
		go func() {
			rawLine, readErr := s.stdoutLine.ReadString('\n')
			ch <- readOutcome{line: rawLine, err: readErr}
		}()

		var outcome readOutcome
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case outcome = <-ch:
		}

		if outcome.err != nil {
			return nil, fmt.Errorf("read stdio response: %w", outcome.err)
		}
		trimmed := strings.TrimSpace(outcome.line)
		if trimmed == "" {
			continue
		}

		var msg struct {
			ID     *int64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
			// Skip non-JSON diagnostic lines if any.
			continue
		}
		// Skip server-initiated notifications (no id).
		if msg.ID == nil {
			continue
		}
		if *msg.ID != expectedID {
			continue
		}
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	}
}

func (s *serverSession) rpcHTTP(ctx context.Context, reqObj map[string]any) (json.RawMessage, error) {
	bodyBytes, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range s.cfg.Headers {
		httpReq.Header.Set(k, v)
	}

	s.ioMu.Lock()
	sid := s.sessionID
	s.ioMu.Unlock()
	if sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		s.ioMu.Lock()
		s.sessionID = newSID
		s.ioMu.Unlock()
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read http response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	payload := extractJSONPayload(respBytes)
	if len(payload) == 0 {
		return nil, nil
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(payload, &rpcResp); err != nil {
		return nil, fmt.Errorf("decode mcp HTTP JSON: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

// extractJSONPayload handles both plain JSON and SSE "data: {...}" responses
// that Streamable HTTP MCP servers may return.
func extractJSONPayload(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return trimmed
	}
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		l := bytes.TrimSpace(line)
		if bytes.HasPrefix(l, []byte("data:")) {
			data := bytes.TrimSpace(bytes.TrimPrefix(l, []byte("data:")))
			if len(data) > 0 && !bytes.Equal(data, []byte("[DONE]")) {
				return data
			}
		}
	}
	return trimmed
}

func (s *serverSession) close() error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	var firstErr error
	if s.stdin != nil {
		if err := s.stdin.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.stdin = nil
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		if err := s.cmd.Wait(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.cmd = nil
	}
	return firstErr
}

// StripSchema removes verbose documentation/metadata keys from a JSON Schema
// while preserving structural types, required fields, enums, and property types
// so tool declarations consume minimal context tokens.
func StripSchema(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	stripped := stripNode(node)
	if stripped == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	out, err := json.Marshal(stripped)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return json.RawMessage(out)
}

var droppedSchemaKeys = map[string]bool{
	"description":  true,
	"title":        true,
	"examples":     true,
	"default":      true,
	"$schema":      true,
	"$id":          true,
	"$comment":     true,
	"deprecated":   true,
	"readOnly":     true,
	"writeOnly":    true,
	"minLength":    true,
	"maxLength":    true,
	"pattern":      true,
	"format":       true,
	"minimum":      true,
	"maximum":      true,
	"minItems":     true,
	"maxItems":     true,
	"uniqueItems":  true,
	"additionalProperties": true,
}

func stripNode(node any) any {
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		keys := make([]string, 0, len(v))
		for k := range v {
			if !droppedSchemaKeys[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := v[k]
			if k == "properties" {
				if propMap, ok := val.(map[string]any); ok {
					cleanProps := make(map[string]any, len(propMap))
					pKeys := make([]string, 0, len(propMap))
					for pk := range propMap {
						pKeys = append(pKeys, pk)
					}
					sort.Strings(pKeys)
					for _, pk := range pKeys {
						cleanProps[pk] = stripNode(propMap[pk])
					}
					out[k] = cleanProps
					continue
				}
			}
			out[k] = stripNode(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, stripNode(item))
		}
		return out
	default:
		return v
	}
}

func truncateDescription(desc string, maxChars int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(desc)), " ")
	if clean == "" {
		return "MCP tool"
	}
	if maxChars <= 3 || len(clean) <= maxChars {
		return clean
	}
	return clean[:maxChars-3] + "..."
}
