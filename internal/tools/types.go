// Package tools implements Apollo's file, search, skill, execution, and
// sub-agent tools along with project-root boundary checks, per-file locking,
// and mode permissions.
package tools

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
)

// PermissionMode controls how tools execute and when user confirmation is required.
type PermissionMode string

const (
	ModePlan   PermissionMode = "plan"
	ModeNormal PermissionMode = "normal"
	ModeYOLO   PermissionMode = "yolo"
	ModeAdmin  PermissionMode = "admin"
)

// ParsePermissionMode normalizes user input into a valid PermissionMode.
func ParsePermissionMode(raw string) (PermissionMode, bool) {
	switch raw {
	case "plan", "Plan", "PLAN":
		return ModePlan, true
	case "normal", "Normal", "NORMAL":
		return ModeNormal, true
	case "yolo", "Yolo", "YOLO":
		return ModeYOLO, true
	case "admin", "Admin", "ADMIN":
		return ModeAdmin, true
	default:
		return "", false
	}
}

// ApprovalRequest describes an action that requires explicit user confirmation.
type ApprovalRequest struct {
	Mode        PermissionMode
	ToolName    string
	Path        string
	Summary     string
	Preview     string
	Diff        string
	Destructive bool
}

// ApprovalFunc prompts the user (for example in TUI or CLI) and returns true
// when the operation is approved. A nil ApprovalFunc defaults to denial for safety.
type ApprovalFunc func(ctx context.Context, req ApprovalRequest) (bool, error)

// SnapshotRecorder records pre-modification file state for a session turn so
// /undo can roll back all file mutations in that turn atomically.
type SnapshotRecorder interface {
	SaveSnapshot(snap db.Snapshot) error
}

// FileReadState tracks the last-read fingerprint of a file range so repeated
// identical reads within a session can return a compact deduplicated notice.
type FileReadState struct {
	ModTimeNano int64
	Size        int64
	Digest      [32]byte
	Offset      int
	Limit       int
	LineCount   int
	TotalLines  int
}

type readStateStore struct {
	mu      sync.RWMutex
	entries map[string]FileReadState
}

func newReadStateStore() *readStateStore {
	return &readStateStore{entries: make(map[string]FileReadState)}
}

// SessionContext holds per-session execution state shared across tool calls.
type SessionContext struct {
	SessionID string
	Turn      int64
	Mode      PermissionMode
	Approve   ApprovalFunc
	Snapshots SnapshotRecorder
	Depth     int

	mu             sync.RWMutex
	reads          *readStateStore
	secretValues   []string
	approvalSource string
}

// SetApprovalSource records how the current tool call's permission decision
// was reached (for example user, denied, unavailable, or mode:yolo). Forks are
// per-call, so concurrent tools never overwrite each other's source.
func (s *SessionContext) SetApprovalSource(source string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.approvalSource = strings.TrimSpace(source)
	s.mu.Unlock()
}

func (s *SessionContext) getApprovalSource() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.approvalSource
}

// GetApprovalSource returns the recorded approval source for this call.
func (s *SessionContext) GetApprovalSource() string { return s.getApprovalSource() }

// NewSessionContext initializes a thread-safe per-session tool context.
func NewSessionContext(sessionID string, turn int64, mode PermissionMode, approve ApprovalFunc, snapshots SnapshotRecorder) *SessionContext {
	if mode == "" {
		mode = ModeNormal
	}
	return &SessionContext{
		SessionID: sessionID,
		Turn:      turn,
		Mode:      mode,
		Approve:   approve,
		Snapshots: snapshots,
		Depth:     0,
		reads:     newReadStateStore(),
	}
}

// ForkForCall returns a per-call execution snapshot that shares the session's
// read-dedup cache while taking its own turn, mode, approval, and snapshot
// bindings. This lets one session lifetime reuse read fingerprints across turns
// without letting stale per-call metadata leak between concurrent batches.
func (s *SessionContext) ForkForCall(turn int64, mode PermissionMode, approve ApprovalFunc, snapshots SnapshotRecorder) *SessionContext {
	if mode == "" {
		mode = ModeNormal
	}
	if s == nil {
		return NewSessionContext("", turn, mode, approve, snapshots)
	}
	s.mu.RLock()
	sessionID := s.SessionID
	depth := s.Depth
	secrets := append([]string(nil), s.secretValues...)
	reads := s.reads
	s.mu.RUnlock()
	if reads == nil {
		reads = newReadStateStore()
	}
	clone := &SessionContext{
		SessionID: sessionID,
		Turn:      turn,
		Mode:      mode,
		Approve:   approve,
		Snapshots: snapshots,
		Depth:     depth,
		reads:     reads,
	}
	clone.SetSecretValues(secrets)
	return clone
}

func (s *SessionContext) getMode() PermissionMode {
	if s == nil {
		return ModeNormal
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Mode == "" {
		return ModeNormal
	}
	return s.Mode
}

// SetMode updates the active permission mode safely.
func (s *SessionContext) SetMode(mode PermissionMode) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.Mode = mode
	s.mu.Unlock()
}

// SetSecretValues registers configured secret values that must be redacted from
// approval previews and model-visible diagnostics for this session.
func (s *SessionContext) SetSecretValues(values []string) {
	if s == nil {
		return
	}
	cleaned := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value == "" || seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	s.mu.Lock()
	s.secretValues = cleaned
	s.mu.Unlock()
}

func (s *SessionContext) getSecretValues() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.secretValues...)
}

func (s *SessionContext) getReadState(key string) (FileReadState, bool) {
	if s == nil {
		return FileReadState{}, false
	}
	s.mu.RLock()
	reads := s.reads
	s.mu.RUnlock()
	if reads == nil {
		return FileReadState{}, false
	}
	reads.mu.RLock()
	defer reads.mu.RUnlock()
	st, ok := reads.entries[key]
	return st, ok
}

func (s *SessionContext) setReadState(key string, st FileReadState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.reads == nil {
		s.reads = newReadStateStore()
	}
	reads := s.reads
	s.mu.Unlock()
	reads.mu.Lock()
	reads.entries[key] = st
	reads.mu.Unlock()
}

func (s *SessionContext) invalidatePath(canonicalPath string) {
	if s == nil {
		return
	}
	s.mu.RLock()
	reads := s.reads
	s.mu.RUnlock()
	if reads == nil {
		return
	}
	reads.mu.Lock()
	defer reads.mu.Unlock()
	prefix := canonicalPath + "\x00"
	for k := range reads.entries {
		if k == canonicalPath || len(k) > len(prefix) && k[:len(prefix)] == prefix {
			delete(reads.entries, k)
		}
	}
}

// FileLockMap provides per-path mutexes so concurrent tool calls touching the
// same file are serialized cleanly without blocking unrelated files.
type FileLockMap struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewFileLockMap creates an empty per-file lock registry.
func NewFileLockMap() *FileLockMap {
	return &FileLockMap{locks: make(map[string]*sync.Mutex)}
}

// Lock acquires the mutex for canonicalPath and returns an unlock function.
func (m *FileLockMap) Lock(canonicalPath string) func() {
	m.mu.Lock()
	lk, ok := m.locks[canonicalPath]
	if !ok {
		lk = &sync.Mutex{}
		m.locks[canonicalPath] = lk
	}
	m.mu.Unlock()

	lk.Lock()
	return lk.Unlock
}

// LockMany acquires per-path mutexes in sorted canonical order and returns a
// single unlock function. Duplicate paths are acquired once so multi-file
// operations cannot deadlock themselves or peers that lock in sorted order.
func (m *FileLockMap) LockMany(canonicalPaths []string) func() {
	if m == nil || len(canonicalPaths) == 0 {
		return func() {}
	}
	paths := make([]string, 0, len(canonicalPaths))
	seen := make(map[string]bool, len(canonicalPaths))
	for _, p := range canonicalPaths {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	sort.Strings(paths)
	unlocks := make([]func(), 0, len(paths))
	for _, p := range paths {
		unlocks = append(unlocks, m.Lock(p))
	}
	return func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
}

// Tool defines an executable tool exposed to the agent and TUI.
type Tool interface {
	Spec() provider.ToolSpec
	Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error)
}

// TrustedExecutor is implemented by tools that can run operator-configured
// commands without interactive approval while retaining their normal safety
// limits (timeouts, process-group cleanup, output caps, environment filtering).
type TrustedExecutor interface {
	ExecuteTrusted(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error)
}

// ExecResult contains structured output for the model and human/TUI display.
type ExecResult struct {
	Output           string
	Summary          string
	Diff             string
	IsError          bool
	Mutated          bool
	MutatedPath      string
	ApprovalSource   string
	TruncationReason string
	Duration         time.Duration
}

// ResolveApprovalSource returns the per-call approval source when a prompt or
// denial occurred, otherwise the supplied automatic-mode fallback.
func ResolveApprovalSource(sess *SessionContext, fallback string) string {
	if src := sess.getApprovalSource(); src != "" {
		return src
	}
	return fallback
}

// DefaultApprovalSource labels automatic decisions made without prompting.
func DefaultApprovalSource(sess *SessionContext) string {
	if sess == nil {
		return ""
	}
	mode := sess.getMode()
	if mode == "" {
		return ""
	}
	return "mode:" + string(mode)
}
