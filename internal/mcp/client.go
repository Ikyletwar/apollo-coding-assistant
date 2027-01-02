package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/redact"
)

const (
	defaultMCPProtocolVersion = "2024-11-05"
	maxMCPResponseBytes       = 4 * 1024 * 1024
	maxMCPPaginationPages     = 64
	defaultMaxTotalMCPTools   = 256
	maxMCPDescriptionBytes    = 4 * 1024
	maxMCPStderrBytes         = 4 * 1024
	// toolCacheTTL bounds how long a tools/list snapshot is reused when a
	// server does not emit notifications/tools/list_changed. Stdio servers
	// invalidate immediately on that notification; HTTP servers rely on TTL.
	toolCacheTTL = 5 * time.Minute
)

// DefaultClient implements Client with per-server lazy initialization,
// concurrency-safe JSON-RPC framing over stdio or HTTP, request-ID routing,
// reconnect recovery, and schema stripping to minimize prompt token overhead.
type DefaultClient struct {
	mu         sync.RWMutex
	configs    map[string]ServerConfig
	order      []string
	sessions   map[string]*serverSession
	httpClient *http.Client
	closed     bool

	secretValues  []string
	maxTotalTools int
}

// NewClient constructs a lazy MCP client from server configurations.
// No subprocesses are started or network calls made until ListTools or CallTool.
func NewClient(configs []ServerConfig, httpClient *http.Client) *DefaultClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	c := &DefaultClient{
		configs:       make(map[string]ServerConfig, len(configs)),
		sessions:      make(map[string]*serverSession, len(configs)),
		httpClient:    httpClient,
		maxTotalTools: defaultMaxTotalMCPTools,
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

// SetSecretEnvValues registers exact secret values that must never be
// inherited by stdio MCP child processes or echoed in bounded diagnostics.
func (c *DefaultClient) SetSecretEnvValues(values []string) {
	if c == nil {
		return
	}
	cleaned := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	c.mu.Lock()
	c.secretValues = cleaned
	for _, sess := range c.sessions {
		sess.mu.Lock()
		sess.secretValues = append([]string(nil), cleaned...)
		sess.mu.Unlock()
	}
	c.mu.Unlock()
}

// SetMaxTotalTools sets the aggregate tool discovery cap across all servers.
// A non-positive value restores the built-in default.
func (c *DefaultClient) SetMaxTotalTools(n int) {
	if c == nil {
		return
	}
	if n <= 0 {
		n = defaultMaxTotalMCPTools
	}
	c.mu.Lock()
	c.maxTotalTools = n
	c.mu.Unlock()
}

// Stderr returns the bounded, redacted stderr tail captured for a stdio
// server session, if any.
func (c *DefaultClient) Stderr(serverName string) string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	sess := c.sessions[strings.TrimSpace(serverName)]
	c.mu.RUnlock()
	if sess == nil {
		return ""
	}
	return sess.stderrTail()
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
// For a single explicit server an error is returned directly; when listing all
// servers, unavailable servers are skipped as long as at least one succeeds.
func (c *DefaultClient) ListTools(ctx context.Context, serverName string) ([]ToolSummary, error) {
	tools, _, err := c.ListToolsDetailed(ctx, serverName)
	return tools, err
}

// ListToolsDetailed is ListTools plus non-fatal per-server unavailability
// warnings. It supports graceful degradation when some servers are offline.
func (c *DefaultClient) ListToolsDetailed(ctx context.Context, serverName string) ([]ToolSummary, []string, error) {
	targets, explicit, err := c.selectServers(serverName)
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var all []ToolSummary
	var warnings []string
	var errs []string
	seen := make(map[string]bool)
	c.mu.RLock()
	maxTotal := c.maxTotalTools
	c.mu.RUnlock()
	if maxTotal <= 0 {
		maxTotal = defaultMaxTotalMCPTools
	}
	for _, cfg := range targets {
		if ctx.Err() != nil {
			if explicit {
				return nil, warnings, ctx.Err()
			}
			warnings = append(warnings, fmt.Sprintf("mcp server %q skipped: %v", cfg.Name, ctx.Err()))
			break
		}
		sess, err := c.ensureSession(ctx, cfg)
		if err != nil {
			wrapped := fmt.Errorf("mcp server %q: %w", cfg.Name, err)
			if explicit {
				return nil, warnings, wrapped
			}
			errs = append(errs, wrapped.Error())
			warnings = append(warnings, wrapped.Error())
			continue
		}
		summaries, err := sess.listTools(ctx)
		if err != nil {
			wrapped := fmt.Errorf("mcp server %q list tools: %w", cfg.Name, err)
			if explicit {
				return nil, warnings, wrapped
			}
			errs = append(errs, wrapped.Error())
			warnings = append(warnings, wrapped.Error())
			continue
		}
		for _, sum := range summaries {
			if len(all) >= maxTotal {
				warnings = append(warnings, fmt.Sprintf("mcp tool list truncated at aggregate cap of %d tools", maxTotal))
				break
			}
			key := sum.Server + "\x00" + sum.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, sum)
		}
		if len(all) >= maxTotal {
			break
		}
	}
	if len(all) == 0 && len(errs) > 0 {
		return nil, warnings, fmt.Errorf("all MCP servers unavailable: %s", strings.Join(errs, "; "))
	}
	return all, warnings, nil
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
	if ctx == nil {
		ctx = context.Background()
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
	c.closed = true
	sessions := make([]*serverSession, 0, len(c.sessions))
	for name, sess := range c.sessions {
		sessions = append(sessions, sess)
		delete(c.sessions, name)
	}
	c.mu.Unlock()

	var firstErr error
	for _, sess := range sessions {
		if err := sess.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *DefaultClient) selectServers(serverName string) ([]ServerConfig, bool, error) {
	target := strings.TrimSpace(serverName)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if target != "" {
		cfg, ok := c.configs[target]
		if !ok {
			return nil, true, fmt.Errorf("mcp server %q is not configured or disabled", target)
		}
		return []ServerConfig{cfg}, true, nil
	}

	out := make([]ServerConfig, 0, len(c.order))
	for _, k := range c.order {
		if cfg, ok := c.configs[k]; ok {
			out = append(out, cfg)
		}
	}
	return out, false, nil
}

func (c *DefaultClient) ensureSession(ctx context.Context, cfg ServerConfig) (*serverSession, error) {
	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		return nil, fmt.Errorf("mcp client is closed")
	}
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.RUnlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, fmt.Errorf("mcp client is closed")
	}
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.Unlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	sess := newServerSession(cfg, c.httpClient, c.secretValues)
	c.sessions[cfg.Name] = sess
	c.mu.Unlock()

	if err := sess.ensureInitialized(ctx); err != nil {
		return nil, err
	}
	return sess, nil
}

type transportError struct{ err error }

func (e *transportError) Error() string { return e.err.Error() }
func (e *transportError) Unwrap() error { return e.err }

func isTransportError(err error) bool {
	var te *transportError
	return errors.As(err, &te)
}

type rpcReply struct {
	result json.RawMessage
	err    error
}

type serverSession struct {
	cfg        ServerConfig
	httpClient *http.Client

	mu            sync.Mutex
	ready         bool
	initializing  bool
	initDone      chan struct{}
	lastInitErr   error
	closing       bool
	generation    int64
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        io.ReadCloser
	procDone      chan struct{}
	procErr       error
	readDone      chan struct{}
	httpSessionID string
	writeMu       sync.Mutex
	pending       map[int64]chan rpcReply
	nextID        atomic.Int64
	toolsMu       sync.Mutex
	cachedTools   []ToolSummary
	toolsCachedAt time.Time
	toolsVersion  uint64
	stderr        *boundedRedactBuffer
	secretValues  []string
}

func newServerSession(cfg ServerConfig, httpClient *http.Client, secretValues []string) *serverSession {
	return &serverSession{
		cfg:          cfg,
		httpClient:   httpClient,
		pending:      make(map[int64]chan rpcReply),
		secretValues: append([]string(nil), secretValues...),
	}
}

// boundedRedactBuffer keeps only the newest maxMCPStderrBytes of subprocess
// stderr, and redacts configured secrets when read.
type boundedRedactBuffer struct {
	mu    sync.Mutex
	buf   []byte
	trunc bool
}

func (b *boundedRedactBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := len(b.buf) + len(p)
	if total <= maxMCPStderrBytes {
		b.buf = append(b.buf, p...)
		return len(p), nil
	}
	b.trunc = true
	combined := append(append([]byte(nil), b.buf...), p...)
	if len(combined) > maxMCPStderrBytes {
		start := len(combined) - maxMCPStderrBytes
		for start < len(combined) && !utf8.RuneStart(combined[start]) {
			start++
		}
		combined = combined[start:]
	}
	b.buf = combined
	return len(p), nil
}

func (b *boundedRedactBuffer) String(secrets []string) string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	text := string(append([]byte(nil), b.buf...))
	truncated := b.trunc
	b.mu.Unlock()
	if text == "" {
		return ""
	}
	text = redact.Text(text, secrets)
	if truncated {
		text = "... [stderr truncated to last " + strconv.Itoa(maxMCPStderrBytes) + " bytes] ...\n" + text
	}
	return strings.TrimSpace(text)
}

func (s *serverSession) stderrTail() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	buf := s.stderr
	secrets := append([]string(nil), s.secretValues...)
	s.mu.Unlock()
	if buf == nil {
		return ""
	}
	return buf.String(secrets)
}

func (s *serverSession) ensureInitialized(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return fmt.Errorf("mcp session is closed")
		}
		if s.ready && s.aliveLocked() {
			s.mu.Unlock()
			return nil
		}
		if s.initializing {
			done := s.initDone
			s.mu.Unlock()
			select {
			case <-done:
				s.mu.Lock()
				lastErr := s.lastInitErr
				ready := s.ready
				s.mu.Unlock()
				if ready {
					return nil
				}
				if lastErr != nil {
					return lastErr
				}
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		s.initializing = true
		done := make(chan struct{})
		s.initDone = done
		s.mu.Unlock()

		err := s.startAndInitialize(ctx)
		if err != nil {
			s.teardown(err)
		}

		s.mu.Lock()
		s.initializing = false
		s.lastInitErr = err
		if err == nil {
			s.ready = true
		}
		close(done)
		s.mu.Unlock()
		return err
	}
}

// aliveLocked must be called with s.mu held.
func (s *serverSession) aliveLocked() bool {
	if s.cfg.Transport != TransportStdio {
		return s.ready
	}
	if s.stdin == nil || s.procDone == nil {
		return false
	}
	select {
	case <-s.procDone:
		return false
	default:
		return true
	}
}

func (s *serverSession) startAndInitialize(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.teardown(nil)

	initParams := map[string]any{
		"protocolVersion": defaultMCPProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "apollo",
			"version": "1.0.0",
		},
	}

	switch s.cfg.Transport {
	case TransportStdio:
		if strings.TrimSpace(s.cfg.Command) == "" {
			return fmt.Errorf("stdio transport requires command")
		}
		cmd := exec.Command(s.cfg.Command, s.cfg.Args...)
		cmd.WaitDelay = 2 * time.Second
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if strings.TrimSpace(s.cfg.Dir) != "" {
			cmd.Dir = s.cfg.Dir
		}
		s.mu.Lock()
		secrets := append([]string(nil), s.secretValues...)
		s.mu.Unlock()
		cmd.Env = buildMCPEnvironment(s.cfg, secrets)
		stderrBuf := &boundedRedactBuffer{}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("stdin pipe: %w", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			return fmt.Errorf("stdout pipe: %w", err)
		}
		cmd.Stderr = stderrBuf
		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			_ = stdout.Close()
			return &transportError{err: fmt.Errorf("start stdio server: %w", err)}
		}

		procDone := make(chan struct{})
		readDone := make(chan struct{})
		s.mu.Lock()
		s.generation++
		gen := s.generation
		s.cmd = cmd
		s.stdin = stdin
		s.stdout = stdout
		s.procDone = procDone
		s.readDone = readDone
		s.stderr = stderrBuf
		s.mu.Unlock()

		go func(gen int64, procDone chan struct{}) {
			waitErr := cmd.Wait()
			s.mu.Lock()
			if s.procDone == procDone {
				s.procErr = waitErr
				s.ready = false
			}
			s.mu.Unlock()
			msg := fmt.Errorf("mcp stdio process exited: %v", waitErr)
			if tail := s.stderrTail(); tail != "" {
				msg = fmt.Errorf("%w (stderr: %s)", msg, tail)
			}
			s.failPendingForGeneration(gen, &transportError{err: msg})
			close(procDone)
		}(gen, procDone)
		go s.readStdioLoop(gen, stdout, readDone)

	case TransportHTTP:
		if strings.TrimSpace(s.cfg.URL) == "" {
			return fmt.Errorf("http transport requires url")
		}
		s.mu.Lock()
		s.generation++
		s.httpSessionID = ""
		s.mu.Unlock()
	default:
		return fmt.Errorf("unsupported mcp transport %q", s.cfg.Transport)
	}

	initCtx, cancel := context.WithTimeout(ctx, s.cfg.effectiveConnectTimeout())
	defer cancel()
	if _, err := s.rpcRaw(initCtx, "initialize", initParams); err != nil {
		return fmt.Errorf("initialize handshake: %w", err)
	}
	if err := s.rpcNotify(initCtx, "notifications/initialized", map[string]any{}); err != nil {
		// Notifications are best-effort and often unanswered by servers.
		if _, isTransport := err.(*transportError); isTransport {
			return fmt.Errorf("initialized notification: %w", err)
		}
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return nil
}

// readBoundedLine reads one newline-delimited line up to max bytes without
// allocating unbounded memory for a misbehaving server.
func readBoundedLine(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > max {
			// Drain the rest of the oversized line before returning an error.
			if err == bufio.ErrBufferFull {
				for err == bufio.ErrBufferFull {
					_, err = r.ReadSlice('\n')
				}
			}
			return nil, fmt.Errorf("stdio response line exceeds %d bytes", max)
		}
		buf = append(buf, chunk...)
		if err == nil {
			return buf, nil
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if len(buf) > 0 {
			return buf, err
		}
		return nil, err
	}
}

func (s *serverSession) readStdioLoop(gen int64, stdout io.ReadCloser, readDone chan struct{}) {
	defer close(readDone)
	defer stdout.Close()
	reader := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := readBoundedLine(reader, maxMCPResponseBytes)
		if len(bytes.TrimSpace(line)) > 0 {
			s.handleResponseLine(line)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			s.mu.Lock()
			genMatch := s.generation == gen && !s.closing
			procDone := s.procDone
			s.mu.Unlock()
			if genMatch {
				// Wait briefly for the process-exit path to finish so its error can
				// include the bounded, redacted stderr tail instead of a bare EOF.
				if procDone != nil {
					select {
					case <-procDone:
					case <-time.After(500 * time.Millisecond):
					}
				}
				msg := fmt.Errorf("stdio reader closed: %w", err)
				if tail := s.stderrTail(); tail != "" {
					msg = fmt.Errorf("%w (stderr: %s)", msg, tail)
				}
				s.invalidate(gen, &transportError{err: msg})
			}
			return
		}
	}
}

func (s *serverSession) handleResponseLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		// Skip non-JSON diagnostic lines emitted by some servers.
		return
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &msg); err != nil {
		return
	}
	if msg.Method == "notifications/tools/list_changed" && (len(msg.ID) == 0 || string(msg.ID) == "null") {
		s.invalidateToolsCache()
		return
	}
	if len(msg.ID) == 0 || string(msg.ID) == "null" || msg.Method != "" {
		return
	}
	id, ok := parseRPCID(msg.ID)
	if !ok {
		return
	}
	s.mu.Lock()
	ch, exists := s.pending[id]
	if exists {
		delete(s.pending, id)
	}
	s.mu.Unlock()
	if !exists {
		return
	}
	reply := rpcReply{result: msg.Result}
	if msg.Error != nil {
		reply.err = msg.Error
	}
	select {
	case ch <- reply:
	default:
	}
}

func parseRPCID(raw json.RawMessage) (int64, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return 0, false
	}
	if strings.HasPrefix(text, "\"") {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, false
		}
		text = str
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

func (s *serverSession) failPending(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingFailLocked(err)
}

// failPendingForGeneration fails pending RPCs only when gen still identifies
// the active transport. A stale process-exit notification must never fail
// requests belonging to a freshly reconnected session.
func (s *serverSession) failPendingForGeneration(gen int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != 0 && s.generation != gen {
		return
	}
	s.pendingFailLocked(err)
}

// invalidate marks the session dead and tears down its transport if the
// generation still matches. It never affects a freshly reconnected session.
func (s *serverSession) invalidate(gen int64, err error) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	if gen != 0 && s.generation != gen {
		s.mu.Unlock()
		return
	}
	s.ready = false
	s.generation++
	stdin := s.stdin
	stdout := s.stdout
	cmd := s.cmd
	procDone := s.procDone
	s.stdin = nil
	s.stdout = nil
	s.cmd = nil
	s.procDone = nil
	s.readDone = nil
	s.pendingFailLocked(err)
	s.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if stdout != nil {
		_ = stdout.Close()
	}
	if cmd != nil {
		killMCPProcess(cmd)
	}
	_ = procDone
	_ = err
}

// minimalMCPEnvKeys lists the non-sensitive parent variables forwarded to
// stdio MCP servers by default. Provider credentials (for example OPENAI_API_KEY
// or ANTHROPIC_API_KEY) are deliberately absent. Operators can pass additional
// variables explicitly with ServerConfig.PassEnv or set values via Env.
var minimalMCPEnvKeys = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
	"TMPDIR": true, "TEMP": true, "TMP": true,
	"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "LANGUAGE": true,
	"TERM": true, "SHELL": true, "TZ": true, "XDG_RUNTIME_DIR": true,
	"SYSTEMROOT": true, "COMSPEC": true, "PATHEXT": true,
}

func buildMCPEnvironment(cfg ServerConfig, secretValues []string) []string {
	parent := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			parent[key] = value
		}
	}
	secrets := make(map[string]bool, len(secretValues))
	for _, value := range secretValues {
		if value != "" {
			secrets[value] = true
		}
	}
	envMap := make(map[string]string)
	for key := range minimalMCPEnvKeys {
		value, ok := parent[key]
		if !ok {
			continue
		}
		if secrets[value] {
			continue
		}
		envMap[key] = value
	}
	for _, key := range cfg.PassEnv {
		key = strings.TrimSpace(key)
		if key == "" || redact.EnvKey(key) {
			continue
		}
		if value, ok := parent[key]; ok && !secrets[value] {
			envMap[key] = value
		}
	}
	for key, value := range cfg.Env {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		envMap[key] = value
	}
	keys := make([]string, 0, len(envMap))
	for key := range envMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+envMap[key])
	}
	return out
}

// killMCPProcess terminates the stdio server and any children it spawned in
// its process group, falling back to killing just the direct process.
func killMCPProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid > 0 {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err == nil {
			return
		}
	}
	_ = cmd.Process.Kill()
}

func (s *serverSession) pendingFailLocked(err error) {
	if err == nil {
		err = &transportError{err: fmt.Errorf("mcp session reset")}
	}
	for id, ch := range s.pending {
		select {
		case ch <- rpcReply{err: err}:
		default:
		}
		delete(s.pending, id)
	}
}

// teardown releases transport resources without permanently closing the
// session, allowing a subsequent call to reconnect/reinitialize.
func (s *serverSession) teardown(err error) {
	s.mu.Lock()
	s.generation++
	stdin := s.stdin
	stdout := s.stdout
	cmd := s.cmd
	procDone := s.procDone
	s.stdin = nil
	s.stdout = nil
	s.cmd = nil
	s.procDone = nil
	s.readDone = nil
	s.ready = false
	s.httpSessionID = ""
	s.pendingFailLocked(err)
	s.mu.Unlock()

	if stdout != nil {
		_ = stdout.Close()
	}
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil {
		killMCPProcess(cmd)
	}
	if procDone != nil {
		select {
		case <-procDone:
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *serverSession) invalidateToolsCache() {
	s.toolsMu.Lock()
	s.cachedTools = nil
	s.toolsCachedAt = time.Time{}
	s.toolsVersion++
	s.toolsMu.Unlock()
}

func (s *serverSession) listTools(ctx context.Context) ([]ToolSummary, error) {
	s.toolsMu.Lock()
	if s.cachedTools != nil && time.Since(s.toolsCachedAt) < toolCacheTTL {
		out := append([]ToolSummary(nil), s.cachedTools...)
		s.toolsMu.Unlock()
		return out, nil
	}
	version := s.toolsVersion
	s.toolsMu.Unlock()

	maxDesc := s.cfg.effectiveMaxDesc()
	maxSchemaBytes := s.cfg.effectiveMaxSchemaBytes()
	seenNames := make(map[string]bool)
	var summaries []ToolSummary
	cursor := ""
	seenCursors := make(map[string]bool)

	for page := 0; page < maxMCPPaginationPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		rawResult, err := s.rpcCall(ctx, "tools/list", params, true)
		if err != nil {
			return nil, err
		}
		var payload struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
				Annotations *struct {
					ReadOnlyHint    *bool `json:"readOnlyHint"`
					DestructiveHint *bool `json:"destructiveHint"`
					IdempotentHint  *bool `json:"idempotentHint"`
					OpenWorldHint   *bool `json:"openWorldHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(rawResult, &payload); err != nil {
			return nil, fmt.Errorf("decode tools/list result: %w", err)
		}
		for _, t := range payload.Tools {
			if len(summaries) >= s.cfg.effectiveMaxTools() {
				break
			}
			tName := strings.TrimSpace(t.Name)
			if tName == "" {
				continue
			}
			qualified := QualifyToolName(s.cfg.Name, tName)
			if seenNames[qualified] {
				continue
			}
			seenNames[qualified] = true
			schema := normalizeToolSchema(t.InputSchema)
			schema = StripSchema(schema)
			schema = limitSchemaBytes(schema, maxSchemaBytes)
			readOnly := false
			if t.Annotations != nil {
				if t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint {
					readOnly = true
				}
				if t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint {
					readOnly = false
				}
			}
			summaries = append(summaries, ToolSummary{
				Server:         s.cfg.Name,
				Name:           tName,
				QualifiedName:  qualified,
				Description:    truncateDescription(t.Description, maxDesc),
				StrippedSchema: schema,
				Trusted:        s.cfg.toolTrusted(tName),
				ReadOnly:       readOnly,
			})
		}
		next := strings.TrimSpace(payload.NextCursor)
		if next == "" || next == cursor || seenCursors[next] {
			break
		}
		seenCursors[next] = true
		cursor = next
	}

	if summaries == nil {
		summaries = []ToolSummary{}
	}
	s.toolsMu.Lock()
	if s.toolsVersion == version {
		s.cachedTools = append([]ToolSummary(nil), summaries...)
		s.toolsCachedAt = time.Now()
	}
	s.toolsMu.Unlock()
	return summaries, nil
}

func normalizeToolSchema(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	if _, hasType := obj["type"]; !hasType {
		obj["type"] = "object"
	}
	normalized, err := json.Marshal(obj)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return normalized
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
	}, false)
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
		return CallResult{Content: string(rawResult)}, nil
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
	return CallResult{Content: text, IsError: parsed.IsError}, nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

func (s *serverSession) rpcCall(ctx context.Context, method string, params any, idempotent bool) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	attempts := 1
	if idempotent {
		attempts = 2
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := s.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		s.mu.Lock()
		gen := s.generation
		s.mu.Unlock()
		callCtx, cancel := context.WithTimeout(ctx, s.cfg.effectiveTimeout())
		result, err := s.rpcRaw(callCtx, method, params)
		cancel()
		if err == nil {
			return result, nil
		}
		lastErr = err
		if !isTransportError(err) {
			return nil, err
		}
		s.invalidate(gen, err)
		if !idempotent || attempt+1 >= attempts || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (s *serverSession) rpcRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := s.nextID.Add(1)
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}

	switch s.cfg.Transport {
	case TransportStdio:
		return s.rpcStdio(ctx, id, reqObj)
	case TransportHTTP:
		return s.rpcHTTP(ctx, reqObj)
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
	if s.cfg.Transport == TransportStdio {
		line, err := json.Marshal(reqObj)
		if err != nil {
			return err
		}
		s.mu.Lock()
		stdin := s.stdin
		s.mu.Unlock()
		if stdin == nil {
			return &transportError{err: fmt.Errorf("stdio session not open")}
		}
		s.writeMu.Lock()
		_, err = stdin.Write(append(line, '\n'))
		s.writeMu.Unlock()
		if err != nil {
			return &transportError{err: fmt.Errorf("write stdio notification: %w", err)}
		}
		return nil
	}
	if s.cfg.Transport == TransportHTTP {
		if ctx == nil {
			ctx = context.Background()
		}
		_, _ = s.rpcHTTP(ctx, reqObj)
	}
	return nil
}

func (s *serverSession) rpcStdio(ctx context.Context, expectedID int64, reqObj map[string]any) (json.RawMessage, error) {
	line, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	stdin := s.stdin
	if stdin == nil {
		s.mu.Unlock()
		return nil, &transportError{err: fmt.Errorf("stdio session not open")}
	}
	ch := make(chan rpcReply, 1)
	s.pending[expectedID] = ch
	gen := s.generation
	s.mu.Unlock()

	removePending := func() {
		s.mu.Lock()
		if cur, ok := s.pending[expectedID]; ok && cur == ch {
			delete(s.pending, expectedID)
		}
		s.mu.Unlock()
	}

	s.writeMu.Lock()
	_, writeErr := stdin.Write(append(line, '\n'))
	s.writeMu.Unlock()
	if writeErr != nil {
		removePending()
		return nil, &transportError{err: fmt.Errorf("write stdio request: %w", writeErr)}
	}
	_ = gen

	select {
	case <-ctx.Done():
		removePending()
		return nil, ctx.Err()
	case reply := <-ch:
		if reply.err != nil {
			return nil, reply.err
		}
		return reply.result, nil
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
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range s.cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	s.mu.Lock()
	sid := s.httpSessionID
	gen := s.generation
	s.mu.Unlock()
	if sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &transportError{err: err}
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		s.mu.Lock()
		if s.generation == gen {
			s.httpSessionID = newSID
		}
		s.mu.Unlock()
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBytes+1))
	if err != nil {
		return nil, &transportError{err: fmt.Errorf("read http response: %w", err)}
	}
	if len(respBytes) > maxMCPResponseBytes {
		return nil, fmt.Errorf("mcp HTTP response exceeds %d bytes", maxMCPResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Errorf("mcp HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
		if resp.StatusCode == http.StatusNotFound && sid != "" || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return nil, &transportError{err: msg}
		}
		return nil, msg
	}

	payloads := extractJSONPayloads(respBytes)
	if len(payloads) == 0 {
		return nil, nil
	}
	expectedID, hasExpectedID := reqObj["id"].(int64)
	var fallbackResult json.RawMessage
	haveFallback := false
	for _, payload := range payloads {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if err := json.Unmarshal(payload, &msg); err != nil {
			return nil, fmt.Errorf("decode mcp HTTP JSON: %w", err)
		}
		idAbsent := len(msg.ID) == 0 || string(msg.ID) == "null"
		if msg.Method != "" {
			// Server notifications may arrive before the response in the same
			// SSE stream. Handle list_changed and ignore other notifications
			// and server-initiated requests.
			if idAbsent && msg.Method == "notifications/tools/list_changed" {
				s.invalidateToolsCache()
			}
			continue
		}
		if !hasExpectedID {
			if msg.Error != nil {
				return nil, msg.Error
			}
			return msg.Result, nil
		}
		if id, ok := parseRPCID(msg.ID); ok && id == expectedID {
			if msg.Error != nil {
				return nil, msg.Error
			}
			return msg.Result, nil
		}
		if idAbsent {
			fallbackResult = msg.Result
			haveFallback = true
		}
	}
	if haveFallback {
		return fallbackResult, nil
	}
	if !hasExpectedID {
		return nil, nil
	}
	return nil, fmt.Errorf("mcp HTTP response missing JSON-RPC response for id %d", expectedID)
}

func (s *serverSession) close() error {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return nil
	}
	s.closing = true
	s.ready = false
	s.generation++
	stdin := s.stdin
	stdout := s.stdout
	cmd := s.cmd
	procDone := s.procDone
	s.stdin = nil
	s.stdout = nil
	s.cmd = nil
	s.procDone = nil
	s.readDone = nil
	s.pendingFailLocked(fmt.Errorf("mcp session closed"))
	s.mu.Unlock()

	var firstErr error
	if stdin != nil {
		if err := stdin.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if stdout != nil {
		_ = stdout.Close()
	}
	if cmd != nil && cmd.Process != nil {
		killMCPProcess(cmd)
		if procDone != nil {
			select {
			case <-procDone:
			case <-time.After(2 * time.Second):
			}
		}
	}
	return firstErr
}

// extractJSONPayloads handles both plain JSON and SSE responses that
// Streamable HTTP MCP servers may return. SSE streams can contain multiple
// JSON-RPC events, including notifications before the actual response.
func extractJSONPayloads(raw []byte) [][]byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return [][]byte{append([]byte(nil), trimmed...)}
	}
	var payloads [][]byte
	var data [][]byte
	flush := func() {
		if len(data) == 0 {
			return
		}
		joined := bytes.TrimSpace(bytes.Join(data, []byte("\n")))
		data = nil
		if len(joined) == 0 || bytes.Equal(joined, []byte("[DONE]")) {
			return
		}
		payloads = append(payloads, append([]byte(nil), joined...))
	}
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		l := bytes.TrimSpace(line)
		if len(l) == 0 {
			flush()
			continue
		}
		if bytes.HasPrefix(l, []byte("data:")) {
			d := bytes.TrimSpace(l[len("data:"):])
			if len(d) > 0 {
				data = append(data, append([]byte(nil), d...))
			}
		}
	}
	flush()
	if len(payloads) == 0 && !bytes.Contains(trimmed, []byte("data:")) {
		return [][]byte{append([]byte(nil), trimmed...)}
	}
	return payloads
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
	"description":          true,
	"title":                true,
	"examples":             true,
	"default":              true,
	"$schema":              true,
	"$id":                  true,
	"$comment":             true,
	"deprecated":           true,
	"readOnly":             true,
	"writeOnly":            true,
	"minLength":            true,
	"maxLength":            true,
	"pattern":              true,
	"format":               true,
	"minimum":              true,
	"maximum":              true,
	"minItems":             true,
	"maxItems":             true,
	"uniqueItems":          true,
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

// limitSchemaBytes keeps a stripped JSON schema valid while enforcing a byte
// cap. It preserves the root type and as many sorted properties/required names
// as fit, then falls back to the minimal object schema if needed.
func limitSchemaBytes(raw json.RawMessage, maxBytes int) json.RawMessage {
	if maxBytes <= 0 {
		maxBytes = 8 * 1024
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) <= maxBytes && json.Valid(trimmed) {
		return append(json.RawMessage(nil), trimmed...)
	}
	fallback := func() json.RawMessage {
		for _, candidate := range []string{
			`{"type":"object","properties":{}}`,
			`{"type":"object"}`,
			`{}`,
		} {
			if len(candidate) <= maxBytes {
				return json.RawMessage(candidate)
			}
		}
		return json.RawMessage(`{}`)
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return fallback()
	}
	result := map[string]any{}
	if typ, ok := obj["type"]; ok {
		if _, isString := typ.(string); isString {
			result["type"] = typ
		} else if list, isList := typ.([]any); isList {
			result["type"] = list
		}
	}
	if _, ok := result["type"]; !ok {
		result["type"] = "object"
	}
	if encoded, err := json.Marshal(result); err != nil || len(encoded) > maxBytes {
		return fallback()
	}
	if props, ok := obj["properties"].(map[string]any); ok {
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		kept := make(map[string]any)
		for _, k := range keys {
			kept[k] = props[k]
			result["properties"] = kept
			encoded, err := json.Marshal(result)
			if err != nil || len(encoded) > maxBytes {
				delete(kept, k)
				if len(kept) == 0 {
					delete(result, "properties")
				}
				break
			}
		}
	}
	if required, ok := obj["required"].([]any); ok && len(required) > 0 {
		if props, ok := result["properties"].(map[string]any); ok {
			var keptRequired []any
			for _, item := range required {
				name, ok := item.(string)
				if !ok {
					continue
				}
				if _, present := props[name]; !present {
					continue
				}
				candidate := make([]any, 0, len(keptRequired)+1)
				candidate = append(candidate, keptRequired...)
				candidate = append(candidate, name)
				result["required"] = candidate
				encoded, err := json.Marshal(result)
				if err != nil || len(encoded) > maxBytes {
					delete(result, "required")
					break
				}
				keptRequired = candidate
			}
			if len(keptRequired) > 0 {
				result["required"] = keptRequired
			}
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > maxBytes {
		return fallback()
	}
	return json.RawMessage(encoded)
}

func truncateDescription(desc string, maxChars int) string {
	clean := strings.ToValidUTF8(desc, "\uFFFD")
	clean = strings.Join(strings.Fields(strings.TrimSpace(clean)), " ")
	if clean == "" {
		return "MCP tool"
	}
	if maxChars <= 0 {
		maxChars = 160
	}
	runes := []rune(clean)
	needsRuneTrunc := len(runes) > maxChars
	needsByteTrunc := len(clean) > maxMCPDescriptionBytes
	if !needsRuneTrunc && !needsByteTrunc {
		return clean
	}
	suffix := "..."
	if maxChars <= len(suffix) {
		suffix = ""
	}
	keep := maxChars - len([]rune(suffix))
	if keep < 0 {
		keep = 0
	}
	if keep > len(runes) {
		keep = len(runes)
	}
	for keep > 0 && len(string(runes[:keep]))+len(suffix) > maxMCPDescriptionBytes {
		keep--
	}
	if len(suffix) > maxMCPDescriptionBytes {
		suffix = ""
	}
	return string(runes[:keep]) + suffix
}
