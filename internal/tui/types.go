// Package tui implements Apollo's full-screen terminal user interface using
// Bubble Tea, Lip Gloss, Bubbles, and Glamour.
package tui

import (
	"context"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

// ModelOption describes an entry available in the Ctrl+P / /model picker.
type ModelOption struct {
	Provider      string
	Model         string
	Label         string
	ContextWindow int
	Thinking      *config.DetectedThinking
}

// SlashCommandMeta describes a slash command shown in / autocomplete.
type SlashCommandMeta struct {
	Name        string
	Description string
	Usage       string
}

// Options configures the Bubble Tea TUI model for a session.
type Options struct {
	Agent                *agent.Agent
	Queue                *agent.PromptQueue
	Store                *db.Store
	Locks                *tools.FileLockMap
	Config               config.Config
	MCPClient            mcp.Client
	ProjectRoot          string
	GlobalConfigDir      string
	SessionID            string
	SessionTitle         string
	ActiveProvider       string
	ActiveModel          string
	Models               []ModelOption
	RefreshModels        func(ctx context.Context, cfg config.Config, activeProvider, activeModel string) ([]ModelOption, map[string]int, error)
	DetectModels         func(ctx context.Context, providerName string, p config.Provider) ([]string, error)
	ModelRefreshInterval time.Duration
	PermissionMode       tools.PermissionMode
	ThinkingLevel        provider.ThinkingLevel
	MaxContextTokens     int
	UsedContext          int
	InitialPins          []string
	Commands             []SlashCommandMeta
	Now                  func() time.Time
}

// usageTotals tracks token counters for a model within the current session.
type usageTotals struct {
	InputTokens      int
	OutputTokens     int
	ReasoningTokens  int
	CacheReadTokens  int
	CacheWriteTokens int
}

func (u usageTotals) total() int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens + u.CacheReadTokens + u.CacheWriteTokens
}

func (u *usageTotals) addUsage(in provider.Usage) {
	u.InputTokens += in.InputTokens
	u.OutputTokens += in.OutputTokens
	u.ReasoningTokens += in.ReasoningTokens
	u.CacheReadTokens += in.CacheReadTokens
	u.CacheWriteTokens += in.CacheWriteTokens
}

// BlockKind identifies the visual type of an item in the scrollable chat log.
type BlockKind string

const (
	BlockUser      BlockKind = "user"
	BlockAssistant BlockKind = "assistant"
	BlockThinking  BlockKind = "thinking"
	BlockTool      BlockKind = "tool"
	BlockQueued    BlockKind = "queued"
	BlockInfo      BlockKind = "info"
	BlockError     BlockKind = "error"
)

// ChatBlock represents a single rendered block in the chat viewport.
type ChatBlock struct {
	ID          string
	Kind        BlockKind
	Title       string
	Content     string
	Diff        string
	Summary     string
	Expanded    bool
	Running     bool
	IsError     bool
	StartedAt   time.Time
	Elapsed     time.Duration
	ToolCallID  string
	QueuedID    string
	SessionTurn int64
}

// PickerKind identifies which interactive overlay/picker is currently open.
type PickerKind string

const (
	PickerNone             PickerKind = ""
	PickerMode             PickerKind = "mode"
	PickerModel            PickerKind = "model"
	PickerThinking         PickerKind = "thinking"
	PickerSessions         PickerKind = "sessions"
	PickerSessionDelete    PickerKind = "session_delete"
	PickerSessionDeleteAll PickerKind = "session_delete_all"
	PickerApproval         PickerKind = "approval"
)

// PickerItem represents a selectable option inside a modal picker.
type PickerItem struct {
	ID       string
	Label    string
	Detail   string
	Provider string
	Model    string
	Thinking provider.ThinkingLevel
	Mode     tools.PermissionMode
}

// ApprovalPrompt holds an in-flight tool permission request from SessionContext.
type ApprovalPrompt struct {
	Request tools.ApprovalRequest
	ReplyCh chan<- bool
}

// AutocompleteKind identifies whether the user is completing a @file or /command.
type AutocompleteKind string

const (
	AutocompleteNone    AutocompleteKind = ""
	AutocompleteFile    AutocompleteKind = "file"
	AutocompleteCommand AutocompleteKind = "command"
)

// AutocompleteCandidate is a single suggestion shown above the input box.
type AutocompleteCandidate struct {
	Kind        AutocompleteKind
	Value       string // e.g. "internal/tui/model.go" or "/model"
	Display     string // e.g. "@internal/tui/model.go" or "/model"
	Description string
}

// --- Bubble Tea Messages (tea.Msg) ---

// AgentEventMsg wraps a streaming or lifecycle event emitted by agent.Agent.Run.
// Generation fences late events from a completed or canceled run.
type AgentEventMsg struct {
	Generation uint64
	Event      agent.Event
}

// AgentRunDoneMsg signals that an active agent.Run invocation has finished.
type AgentRunDoneMsg struct {
	Generation uint64
	FinalText  string
	Err        error
}

// ApprovalRequestMsg asks the TUI to present an approval prompt to the user.
type ApprovalRequestMsg struct {
	Generation uint64
	Ctx        context.Context
	Request    tools.ApprovalRequest
	ReplyCh    chan<- bool
}

// SessionsLoadedMsg carries stored SQLite sessions for the /sessions picker.
type SessionsLoadedMsg struct {
	Sessions []db.Session
	Err      error
}

// ProjectFilesLoadedMsg carries candidate project file paths for @file autocomplete.
type ProjectFilesLoadedMsg struct {
	Files []string
}

// StatusNoticeMsg displays a transient or informational status message in the chat log.
type StatusNoticeMsg struct {
	Text    string
	IsError bool
}

// spinnerTickMsg advances the loading/thinking animation while an agent run is
// active.
type spinnerTickMsg struct{}

// SessionSwitchedMsg updates active session metadata after /new or /sessions.
type SessionSwitchedMsg struct {
	SessionID string
	Title     string
	ClearLog  bool
}

// ModelsRefreshedMsg carries an updated model catalog discovered from provider
// endpoints (or the local cache) into the TUI event loop.
type ModelsRefreshedMsg struct {
	Models         []ModelOption
	ContextWindows map[string]int
	Err            error
	Manual         bool
	Version        uint64
}

// modelsRefreshTickMsg triggers a periodic background provider model refresh.
type modelsRefreshTickMsg struct{}
