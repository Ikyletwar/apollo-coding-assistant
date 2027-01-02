package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const doubleCtrlCWindow = 2 * time.Second

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// modelLifecycle holds shutdown state shared between the UI model and the
// goroutines it launches. It is allocated separately so goroutines can capture
// a stable pointer without racing on Model copies in tests.
type modelLifecycle struct {
	activeWG     sync.WaitGroup
	shuttingDown atomic.Bool
}

// SlashActionOutcome allows an external command router (wired in later phases)
// to execute or hand off a slash command while keeping TUI state synchronized.
type SlashActionOutcome struct {
	Handled         bool
	Notice          string
	IsError         bool
	ClearChat       bool
	NewSessionID    string
	NewTitle        string
	NewMode         tools.PermissionMode
	NewProvider     string
	NewModel        string
	NewThinking     provider.ThinkingLevel
	UsedTokens      int
	MaxTokens       int
	RefreshModels   bool
	OpenPicker      PickerKind
	OpenConnectForm bool
	PendingConnect  *connectRequest
	PickerItems     []PickerItem
	PendingAdmin    bool
	ReplacePins     bool
	Pins            []string
	Quit            bool
	ForwardPrompt   string
}

// SlashHandler processes slash commands entered in the TUI input box.
type SlashHandler func(ctx context.Context, raw string, model *Model) (SlashActionOutcome, error)

// Model is the full-screen Bubble Tea TUI model for Apollo.
type Model struct {
	opts   Options
	styles Styles

	width  int
	height int
	ready  bool

	viewport viewport.Model
	input    textarea.Model

	blocks         []ChatBlock
	activeStreamID string
	activeThinkID  string
	toolBlockByID  map[string]int
	queuedBlockBy  map[string]int

	agentRunning         bool
	cancelRun            context.CancelFunc
	runSeq               int
	runStartedAt         time.Time
	spinnerFrame         int
	runThinkingRequested bool
	runThinkingReceived  bool
	runTextReceived      bool

	commandRunning bool
	commandName    string
	commandCancel  context.CancelFunc

	lifecycle        *modelLifecycle
	generation       uint64
	activeGeneration uint64
	shutdownTimeout  time.Duration

	activeProvider  string
	activeModel     string
	permissionMode  tools.PermissionMode
	thinkingLevel   provider.ThinkingLevel
	usedContext     int
	maxContext      int
	pins            []string
	sessionID       string
	sessionTitle    string
	usageByModel    map[string]usageTotals
	usageModelOrder []string

	connectForm         *connectFormState
	connectDetecting    bool
	modelCatalogVersion uint64

	pickerKind   PickerKind
	pickerItems  []PickerItem
	pickerCursor int
	pickerQuery  string
	pendingAdmin bool

	sessionDeleteID    string
	sessionDeleteLabel string
	sessionDeleteAll   bool

	approvalQueue []ApprovalPrompt

	projectFiles []string
	commands     []SlashCommandMeta
	acKind       AutocompleteKind
	acCandidates []AutocompleteCandidate
	acCursor     int
	acStart      int
	acEnd        int

	slashHandler        SlashHandler
	defaultSlashHandler bool
	eventSender         func(tea.Msg)
	runCtx              context.Context
	nextBlockID         int
	lastCtrlC           time.Time
	now                 func() time.Time
	quitting            bool

	refreshingModels  bool
	lastModelsRefresh time.Time
}

// NewModel initializes the TUI model with alternate-screen components.
func NewModel(opts Options, slashHandler ...SlashHandler) *Model {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	mode := opts.PermissionMode
	if mode == "" {
		mode = tools.ModeNormal
	}
	think := opts.ThinkingLevel
	if think == "" {
		think = provider.ThinkingNone
	}

	cmds := opts.Commands
	if len(cmds) == 0 {
		cmds = DefaultSlashCommands()
	}

	maxCtx := opts.MaxContextTokens
	initialModel := strings.TrimSpace(opts.ActiveModel)
	if initialModel == "" {
		initialModel = strings.TrimSpace(opts.Config.Model)
	}
	if cfgCtx := opts.Config.EffectiveContextWindow(initialModel, maxCtx); cfgCtx > 0 {
		maxCtx = cfgCtx
	}
	if maxCtx <= 0 {
		maxCtx = 128000
	}

	ta := textarea.New()
	ta.Placeholder = "Ask anything…  @ files · / commands"
	ta.Prompt = "› "
	ta.FocusedStyle.Prompt = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	ta.BlurredStyle.Prompt = lipgloss.NewStyle().Foreground(colDim)
	ta.FocusedStyle.Placeholder = lipgloss.NewStyle().Foreground(colDim).Italic(true)
	ta.BlurredStyle.Placeholder = lipgloss.NewStyle().Foreground(colDim)
	ta.FocusedStyle.Text = lipgloss.NewStyle().Foreground(colText)
	ta.BlurredStyle.Text = lipgloss.NewStyle().Foreground(colText)
	ta.FocusedStyle.Base = lipgloss.NewStyle().Foreground(colText)
	ta.BlurredStyle.Base = lipgloss.NewStyle().Foreground(colText)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.BlurredStyle.CursorLine = lipgloss.NewStyle()
	// Show the prompt marker only on the first visual line; continuation and
	// wrapped lines are indented to align with the text.
	ta.SetPromptFunc(2, func(lineIdx int) string {
		if lineIdx == 0 {
			return "› "
		}
		return "  "
	})
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetHeight(3)
	ta.Focus()

	vp := viewport.New(80, 20)

	var handler SlashHandler
	defaultHandler := false
	if len(slashHandler) > 0 {
		handler = slashHandler[0]
	} else {
		handler = NewDefaultSlashHandler()
		defaultHandler = true
	}

	m := &Model{
		opts:                opts,
		lifecycle:           &modelLifecycle{},
		styles:              DefaultStyles(),
		width:               80,
		height:              24,
		viewport:            vp,
		input:               ta,
		toolBlockByID:       make(map[string]int),
		queuedBlockBy:       make(map[string]int),
		activeProvider:      strings.TrimSpace(opts.ActiveProvider),
		activeModel:         strings.TrimSpace(opts.ActiveModel),
		permissionMode:      mode,
		thinkingLevel:       think,
		usedContext:         opts.UsedContext,
		maxContext:          maxCtx,
		pins:                append([]string(nil), opts.InitialPins...),
		sessionID:           strings.TrimSpace(opts.SessionID),
		sessionTitle:        strings.TrimSpace(opts.SessionTitle),
		usageByModel:        make(map[string]usageTotals),
		commands:            cmds,
		slashHandler:        handler,
		defaultSlashHandler: defaultHandler,
		runCtx:              context.Background(),
		now:                 nowFn,
	}

	if m.activeModel == "" {
		m.activeModel = strings.TrimSpace(opts.Config.Model)
	}
	if m.activeProvider == "" {
		m.activeProvider = strings.TrimSpace(opts.Config.Provider)
	}
	if opts.Agent != nil {
		// The model's initial mode and thinking level are authoritative for the
		// agent so the status bar and request parameters never drift apart.
		opts.Agent.SetPermissionMode(mode)
		opts.Agent.SetThinkingLevel(think)
		opts.Agent.SetPins(m.pins)
	}

	m.syncPromptQueueVisuals()
	m.refreshViewport(true)
	return m
}

// Init starts initial background file scan for @file autocomplete and, when
// configured, an initial provider model catalog refresh.
func (m *Model) Init() tea.Cmd {
	root := m.opts.ProjectRoot
	cmds := []tea.Cmd{
		textarea.Blink,
		func() tea.Msg {
			return ProjectFilesLoadedMsg{Files: CollectProjectFiles(root, 300)}
		},
	}
	if m.opts.RefreshModels != nil {
		if cmd := m.refreshModelsCmd(false); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.modelsRefreshTickCmd(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// SetProjectFiles updates cached project files used by @file autocomplete.
func (m *Model) SetProjectFiles(files []string) {
	m.projectFiles = append([]string(nil), files...)
	m.updateAutocomplete()
}

// SetConfig updates runtime config reference.
func (m *Model) SetConfig(cfg config.Config) {
	m.opts.Config = cfg
}

// SetEventSender installs the sink used to deliver asynchronous agent events
// back into the Bubble Tea event loop. The runner installs program.Send.
func (m *Model) SetEventSender(send func(tea.Msg)) {
	m.eventSender = send
}

// SetRunContext sets the parent context for agent runs started from this
// model. The runner binds it to the Bubble Tea program lifecycle.
func (m *Model) SetRunContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.runCtx = ctx
}

func (m *Model) parentContext() context.Context {
	if m.runCtx == nil {
		return context.Background()
	}
	return m.runCtx
}

func (m *Model) newBlockID(prefix string) string {
	m.nextBlockID++
	return fmt.Sprintf("%s-%d", prefix, m.nextBlockID)
}

// Mode returns the current permission mode.
func (m *Model) Mode() tools.PermissionMode {
	return m.permissionMode
}

// ActiveModelName returns the currently selected model ID.
func (m *Model) ActiveModelName() string {
	return m.activeModel
}

// ActiveThinkingLevel returns the currently selected thinking level.
func (m *Model) ActiveThinkingLevel() provider.ThinkingLevel {
	return m.thinkingLevel
}

// Blocks returns a snapshot of chat blocks (useful for tests and inspection).
func (m *Model) Blocks() []ChatBlock {
	out := make([]ChatBlock, len(m.blocks))
	copy(out, m.blocks)
	return out
}

// IsRunning reports whether an agent turn, async slash command, or provider
// model detection is executing.
func (m *Model) IsRunning() bool {
	return m.agentRunning || m.commandRunning || m.connectDetecting
}

// sessionUsageTotals returns cumulative token usage across models in this
// session, falling back to the agent's token counter when needed.
func (m *Model) sessionUsageTotals() usageTotals {
	var total usageTotals
	for _, u := range m.usageByModel {
		total.InputTokens += u.InputTokens
		total.OutputTokens += u.OutputTokens
		total.ReasoningTokens += u.ReasoningTokens
		total.CacheReadTokens += u.CacheReadTokens
		total.CacheWriteTokens += u.CacheWriteTokens
	}
	if m.opts.Agent != nil {
		a := m.opts.Agent.UsageTotals()
		total = usageTotals{
			InputTokens:      a.InputTokens,
			OutputTokens:     a.OutputTokens,
			ReasoningTokens:  a.ReasoningTokens,
			CacheReadTokens:  a.CacheReadTokens,
			CacheWriteTokens: a.CacheWriteTokens,
		}
	}
	return total
}

// InputValue returns current text inside the input box.
func (m *Model) InputValue() string {
	return m.input.Value()
}

// ActivePicker returns the currently open modal picker kind.
func (m *Model) ActivePicker() PickerKind {
	return m.pickerKind
}

// AutocompleteState returns active autocomplete kind and candidate count.
func (m *Model) AutocompleteState() (AutocompleteKind, []AutocompleteCandidate, int) {
	return m.acKind, m.acCandidates, m.acCursor
}

func (m *Model) ensureLifecycle() *modelLifecycle {
	if m.lifecycle == nil {
		m.lifecycle = &modelLifecycle{}
	}
	return m.lifecycle
}

func (m *Model) isShuttingDown() bool {
	return m.lifecycle != nil && m.lifecycle.shuttingDown.Load()
}

// MakeApprovalFunc returns an ApprovalFunc that routes tool permission prompts
// into the TUI's modal approval queue safely.
func (m *Model) MakeApprovalFunc(send func(tea.Msg)) tools.ApprovalFunc {
	return m.makeApprovalFunc(send, 0)
}

func (m *Model) makeApprovalFunc(send func(tea.Msg), generation uint64) tools.ApprovalFunc {
	lc := m.ensureLifecycle()
	return func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
		if lc.shuttingDown.Load() {
			return false, nil
		}
		replyCh := make(chan bool, 1)
		msg := ApprovalRequestMsg{
			Generation: generation,
			Ctx:        ctx,
			Request:    req,
			ReplyCh:    replyCh,
		}
		if send != nil {
			if lc.shuttingDown.Load() {
				return false, nil
			}
			send(msg)
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case approved := <-replyCh:
			return approved, nil
		}
	}
}

// Update handles Bubble Tea messages, keyboard shortcuts, pickers, and streaming events.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch ev := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = maxInt(ev.Width, 20)
		m.height = maxInt(ev.Height, 8)
		m.ready = true
		m.refreshViewport(false)
		return m, nil

	case ProjectFilesLoadedMsg:
		m.SetProjectFiles(ev.Files)
		return m, nil

	case SessionsLoadedMsg:
		if ev.Err != nil {
			m.appendNotice("Failed to load sessions: "+ev.Err.Error(), true)
			m.refreshViewport(true)
			return m, nil
		}
		m.openPicker(PickerSessions, sessionPickerItems(ev.Sessions, m.opts.Store), false)
		return m, nil

	case StatusNoticeMsg:
		m.appendNotice(ev.Text, ev.IsError)
		m.refreshViewport(true)
		return m, nil

	case SessionSwitchedMsg:
		m.sessionID = ev.SessionID
		m.sessionTitle = ev.Title
		if ev.ClearLog {
			m.blocks = nil
			m.toolBlockByID = make(map[string]int)
			m.queuedBlockBy = make(map[string]int)
			m.activeStreamID = ""
			m.activeThinkID = ""
			m.usedContext = 0
		}
		m.refreshViewport(true)
		return m, nil

	case ModelsRefreshedMsg:
		m.refreshingModels = false
		if ev.Version != m.modelCatalogVersion {
			// Provider config changed while this refresh was in flight; discard
			// the stale catalog and refresh again with the current config.
			return m, m.refreshModelsCmd(false)
		}
		m.applyModelsRefresh(ev)
		return m, nil

	case connectDetectedMsg:
		return m.handleConnectDetected(ev)

	case modelsRefreshTickMsg:
		if m.opts.RefreshModels == nil {
			return m, nil
		}
		return m, tea.Batch(m.refreshModelsCmd(false), m.modelsRefreshTickCmd())

	case ApprovalRequestMsg:
		if m.isShuttingDown() ||
			(ev.Generation != 0 && ev.Generation != m.activeGeneration) ||
			(ev.Ctx != nil && ev.Ctx.Err() != nil) {
			denyApproval(ev.ReplyCh)
			return m, nil
		}
		m.approvalQueue = append(m.approvalQueue, ApprovalPrompt{
			Request: ev.Request,
			ReplyCh: ev.ReplyCh,
		})
		if m.pickerKind != PickerApproval {
			m.presentNextApproval()
		}
		return m, nil

	case AgentEventMsg:
		if m.isShuttingDown() || (ev.Generation != 0 && ev.Generation != m.activeGeneration) {
			return m, nil
		}
		m.promoteDrainedQueued()
		m.handleAgentEvent(ev.Event)
		m.refreshViewport(true)
		return m, nil

	case AgentRunDoneMsg:
		if ev.Generation != 0 && ev.Generation != m.activeGeneration {
			return m, nil
		}
		m.activeGeneration = 0
		m.agentRunning = false
		m.cancelRun = nil
		m.runStartedAt = time.Time{}
		m.clearPendingApprovals()
		m.finishRunningBlocks()
		if ev.Err == nil && m.runThinkingRequested && !m.runThinkingReceived && m.runTextReceived {
			m.appendNotice("Thinking text was not provided by the model or provider for this response. The selected level does not guarantee visible thinking.", false)
		}
		m.promoteDrainedQueued()
		m.syncPromptQueueVisuals()
		if ev.Err != nil && ev.Err != context.Canceled {
			var verifyErr *agent.VerificationError
			if errors.As(ev.Err, &verifyErr) {
				msg := verifyErr.Error()
				if msg != "" {
					msg = strings.ToUpper(msg[:1]) + msg[1:]
				}
				m.appendNotice(msg, true)
			} else {
				m.appendNotice("Agent error: "+ev.Err.Error(), true)
			}
		}
		startedFollowUp := false
		if ev.Err == nil {
			startedFollowUp = m.flushQueuedAfterRun()
		}
		m.refreshViewport(true)
		if startedFollowUp {
			return m, m.spinnerTickCmd()
		}
		return m, nil

	case slashCommandDoneMsg:
		if ev.Generation != 0 && ev.Generation != m.activeGeneration {
			return m, nil
		}
		m.activeGeneration = 0
		m.commandRunning = false
		m.commandName = ""
		m.commandCancel = nil
		m.clearPendingApprovals()
		return m, m.applySlashActionOutcome(ev.Outcome, ev.Err)

	case spinnerTickMsg:
		if !m.agentRunning {
			return m, nil
		}
		m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		m.refreshViewport(false)
		return m, m.spinnerTickCmd()

	case tea.KeyMsg:
		return m.handleKeyMsg(ev)
	}

	var cmd tea.Cmd
	if m.pickerKind == PickerNone && m.connectForm == nil {
		m.input, cmd = m.input.Update(msg)
		m.updateAutocomplete()
	}
	return m, cmd
}

func (m *Model) handleKeyMsg(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Double Ctrl+C always exits cleanly from any state.
	if key.Type == tea.KeyCtrlC || key.String() == "ctrl+c" {
		now := m.now()
		if !m.lastCtrlC.IsZero() && now.Sub(m.lastCtrlC) <= doubleCtrlCWindow {
			m.cancelActiveRun()
			m.resolvePendingApprovals(false)
			m.quitting = true
			return m, tea.Quit
		}
		m.lastCtrlC = now
		if m.connectForm != nil {
			m.connectForm = nil
			m.connectDetecting = false
			m.appendNotice("Provider setup canceled.", false)
			m.refreshViewport(true)
			return m, nil
		}
		if m.pickerKind != PickerNone {
			m.closeActivePicker(false)
			m.appendNotice("Press Ctrl+C again within 2s to exit Apollo.", false)
			m.refreshViewport(true)
			return m, nil
		}
		if strings.TrimSpace(m.input.Value()) != "" {
			m.input.Reset()
			m.clearAutocomplete()
		}
		m.appendNotice("Input cleared. Press Ctrl+C again within 2s to exit.", false)
		m.refreshViewport(true)
		return m, nil
	}

	// Reset double-Ctrl+C timer on any other key.
	m.lastCtrlC = time.Time{}

	if m.connectForm != nil {
		return m.handleConnectKey(key)
	}

	// Handle active modal picker first.
	if m.pickerKind != PickerNone {
		return m.handlePickerKey(key)
	}

	// Global shortcuts.
	switch {
	case key.Type == tea.KeyEsc || key.String() == "esc":
		if m.acKind != AutocompleteNone {
			m.clearAutocomplete()
			return m, nil
		}
		if m.agentRunning || m.commandRunning {
			m.cancelActiveRun()
			if m.agentRunning {
				m.appendNotice("Stopping active stream/tool...", false)
			} else {
				m.appendNotice("Canceling "+nonEmptyOr(m.commandName, "command")+"...", false)
			}
			m.refreshViewport(true)
		}
		return m, nil

	case key.String() == "shift+tab":
		m.cyclePermissionMode()
		m.refreshViewport(false)
		return m, nil

	// Note: KeyCtrlM is an alias for KeyEnter (carriage return) in terminals,
	// so it must never be used as a shortcut. Use Ctrl+P for the model picker.
	case key.Type == tea.KeyCtrlP || key.String() == "ctrl+p":
		return m, m.openModelPicker()

	case key.String() == "alt+t" || key.String() == "alt+T":
		m.cycleThinkingLevel()
		m.refreshViewport(false)
		return m, nil

	case key.Type == tea.KeyCtrlO || key.String() == "ctrl+o":
		m.toggleLatestCollapsible()
		m.refreshViewport(true)
		return m, nil

	case key.String() == "alt+o" || key.String() == "alt+O":
		m.toggleLatestThinking()
		m.refreshViewport(false)
		return m, nil

	case key.Type == tea.KeyUp || key.String() == "up":
		if m.acKind != AutocompleteNone {
			if m.acCursor > 0 {
				m.acCursor--
			}
			return m, nil
		}
		if strings.TrimSpace(m.input.Value()) == "" {
			if m.popLastQueuedToInput() {
				m.refreshViewport(true)
				return m, nil
			}
		}

	case key.Type == tea.KeyDown || key.String() == "down":
		if m.acKind != AutocompleteNone {
			if m.acCursor < len(m.acCandidates)-1 {
				m.acCursor++
			}
			return m, nil
		}

	case key.Type == tea.KeyTab || key.String() == "tab":
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			m.acceptAutocomplete(m.acCandidates[m.acCursor])
			return m, nil
		}

	case (key.Type == tea.KeyEnter || key.String() == "enter") && !key.Alt:
		// If the user already typed a complete slash command (for example
		// "/mode" even though "/model" also shares that prefix), Enter should
		// execute it instead of only completing it. Partial input still
		// accepts the highlighted autocomplete candidate.
		if m.acKind == AutocompleteCommand && m.hasExactSlashAutocomplete() {
			m.clearAutocomplete()
			return m.submitInput()
		}
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			m.acceptAutocomplete(m.acCandidates[m.acCursor])
			return m, nil
		}
		return m.submitInput()
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	m.updateAutocomplete()
	return m, cmd
}

func (m *Model) handlePickerKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.pickerKind == PickerApproval {
		switch strings.ToLower(key.String()) {
		case "y":
			m.closeActivePicker(true)
			return m, nil
		case "n", "esc":
			m.closeActivePicker(false)
			return m, nil
		case "up", "k":
			if m.pickerCursor > 0 {
				m.pickerCursor--
			}
			return m, nil
		case "down", "j":
			if m.pickerCursor < len(m.pickerItems)-1 {
				m.pickerCursor++
			}
			return m, nil
		case "enter":
			if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
				chosen := m.pickerItems[m.pickerCursor]
				m.closeActivePicker(chosen.ID == "approve" || chosen.ID == "confirm-admin")
			}
			return m, nil
		}
		return m, nil
	}
	if m.pickerKind == PickerSessionDelete || m.pickerKind == PickerSessionDeleteAll {
		switch strings.ToLower(key.String()) {
		case "y":
			m.resolveSessionDeletePicker(true)
			return m, nil
		case "n", "esc":
			m.resolveSessionDeletePicker(false)
			return m, nil
		case "up", "k":
			if m.pickerCursor > 0 {
				m.pickerCursor--
			}
			return m, nil
		case "down", "j":
			if m.pickerCursor < len(m.pickerItems)-1 {
				m.pickerCursor++
			}
			return m, nil
		case "enter":
			if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
				chosen := m.pickerItems[m.pickerCursor]
				m.resolveSessionDeletePicker(strings.HasPrefix(chosen.ID, "confirm-"))
			}
			return m, nil
		}
		return m, nil
	}
	if m.pickerKind == PickerModel {
		if key.String() == "ctrl+r" || key.Type == tea.KeyCtrlR {
			return m, m.refreshModelsCmd(true)
		}
		switch {
		case key.Type == tea.KeyEsc || key.String() == "esc":
			if m.pickerQuery != "" {
				m.setModelPickerQuery("")
				return m, nil
			}
			m.closeActivePicker(false)
			return m, nil
		case key.Type == tea.KeyBackspace || key.String() == "backspace":
			if m.pickerQuery != "" {
				runes := []rune(m.pickerQuery)
				m.setModelPickerQuery(string(runes[:len(runes)-1]))
			}
			return m, nil
		case key.Type == tea.KeyCtrlU || key.String() == "ctrl+u":
			if m.pickerQuery != "" {
				m.setModelPickerQuery("")
			}
			return m, nil
		case key.Type == tea.KeySpace:
			m.setModelPickerQuery(m.pickerQuery + " ")
			return m, nil
		case key.Type == tea.KeyRunes && !key.Alt:
			if len(key.Runes) > 0 {
				m.setModelPickerQuery(m.pickerQuery + string(key.Runes))
			}
			return m, nil
		}
	}
	if m.pickerKind == PickerSessions {
		switch key.String() {
		case "d", "delete":
			if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
				m.openSessionDeleteConfirm(m.pickerItems[m.pickerCursor])
			}
			return m, nil
		case "D", "ctrl+d":
			m.openDeleteAllSessionsConfirm()
			return m, nil
		}
		if key.Type == tea.KeyDelete {
			if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
				m.openSessionDeleteConfirm(m.pickerItems[m.pickerCursor])
			}
			return m, nil
		}
	}

	switch {
	case key.Type == tea.KeyEsc || key.String() == "esc":
		m.closeActivePicker(false)
		return m, nil

	case key.Type == tea.KeyUp || key.String() == "up" || key.String() == "k":
		if m.pickerCursor > 0 {
			m.pickerCursor--
		}
		return m, nil

	case key.Type == tea.KeyDown || key.String() == "down" || key.String() == "j":
		if m.pickerCursor < len(m.pickerItems)-1 {
			m.pickerCursor++
		}
		return m, nil

	case key.Type == tea.KeyPgUp || key.String() == "pgup":
		m.pickerCursor = maxInt(m.pickerCursor-m.pickerPageSize(), 0)
		return m, nil

	case key.Type == tea.KeyPgDown || key.String() == "pgdown":
		if n := len(m.pickerItems); n > 0 {
			m.pickerCursor = minInt(m.pickerCursor+m.pickerPageSize(), n-1)
		}
		return m, nil

	case key.Type == tea.KeyHome || key.String() == "home":
		m.pickerCursor = 0
		return m, nil

	case key.Type == tea.KeyEnd || key.String() == "end":
		if n := len(m.pickerItems); n > 0 {
			m.pickerCursor = n - 1
		}
		return m, nil

	case key.Type == tea.KeyEnter || key.String() == "enter":
		if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
			chosen := m.pickerItems[m.pickerCursor]
			m.applyPickerSelection(chosen)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) openPicker(kind PickerKind, items []PickerItem, pendingAdmin bool) {
	m.pickerKind = kind
	m.pickerItems = items
	m.pickerCursor = 0
	m.pickerQuery = ""
	m.pendingAdmin = pendingAdmin
	m.sessionDeleteID = ""
	m.sessionDeleteLabel = ""
	m.sessionDeleteAll = false
}

func (m *Model) openSessionDeleteConfirm(item PickerItem) {
	label := item.Label
	if detail := strings.TrimSpace(item.Detail); detail != "" && detail != item.Label {
		label += " — " + detail
	}
	m.openPicker(PickerSessionDelete, []PickerItem{
		{ID: "confirm-delete", Label: "[y] Delete session", Detail: label},
		{ID: "cancel-delete", Label: "[n] Keep session", Detail: "Cancel deletion"},
	}, false)
	m.sessionDeleteID = item.ID
	m.sessionDeleteLabel = label
	m.sessionDeleteAll = false
}

func (m *Model) openDeleteAllSessionsConfirm() {
	count := len(m.pickerItems)
	m.openPicker(PickerSessionDeleteAll, []PickerItem{
		{ID: "confirm-delete-all", Label: "[y] Delete ALL sessions", Detail: fmt.Sprintf("Permanently delete all %d saved sessions", count)},
		{ID: "cancel-delete-all", Label: "[n] Cancel", Detail: "Keep all sessions"},
	}, false)
	m.sessionDeleteAll = true
	m.sessionDeleteID = ""
	m.sessionDeleteLabel = fmt.Sprintf("%d sessions", count)
}

func (m *Model) resolveSessionDeletePicker(confirmed bool) {
	target := m.sessionDeleteID
	all := m.sessionDeleteAll
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pendingAdmin = false
	m.sessionDeleteID = ""
	m.sessionDeleteLabel = ""
	m.sessionDeleteAll = false
	if !confirmed {
		m.appendNotice("Session deletion canceled.", false)
		m.refreshViewport(true)
		return
	}
	if all {
		msg, err := m.deleteAllSavedSessions()
		if err != nil {
			m.appendNotice("Failed to delete all sessions: "+err.Error(), true)
		} else {
			m.appendNotice(msg, false)
		}
		m.refreshViewport(true)
		return
	}
	wasActive := target == m.sessionID
	msg, err := m.deleteSavedSession(target)
	if err != nil {
		m.appendNotice("Failed to delete session: "+err.Error(), true)
		m.refreshViewport(true)
		return
	}
	m.appendNotice(msg, false)
	if !wasActive && m.opts.Store != nil {
		if sessions, lerr := m.opts.Store.ListSessions(); lerr == nil && len(sessions) > 0 {
			m.openPicker(PickerSessions, sessionPickerItems(sessions, m.opts.Store), false)
		}
	}
	m.refreshViewport(true)
}

func (m *Model) closeActivePicker(approved bool) {
	kind := m.pickerKind
	wasAdmin := m.pendingAdmin
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pickerQuery = ""
	m.pendingAdmin = false
	m.sessionDeleteID = ""
	m.sessionDeleteLabel = ""
	m.sessionDeleteAll = false

	if kind == PickerApproval && len(m.approvalQueue) > 0 {
		cur := m.approvalQueue[0]
		m.approvalQueue = m.approvalQueue[1:]
		select {
		case cur.ReplyCh <- approved:
		default:
		}
		if len(m.approvalQueue) > 0 {
			m.presentNextApproval()
		}
		m.refreshViewport(true)
		return
	}

	if wasAdmin {
		if approved {
			m.setPermissionMode(tools.ModeAdmin)
			m.appendNotice("Admin mode enabled (unrestricted access active).", true)
		} else {
			m.appendNotice("Admin mode activation canceled.", false)
		}
		m.refreshViewport(true)
	}
}

func (m *Model) presentNextApproval() {
	if len(m.approvalQueue) == 0 {
		return
	}
	next := m.approvalQueue[0]
	label := next.Request.Summary
	if strings.TrimSpace(label) == "" {
		label = fmt.Sprintf("Allow %s on %s?", next.Request.ToolName, next.Request.Path)
	}
	m.pickerKind = PickerApproval
	m.pickerItems = []PickerItem{
		{ID: "approve", Label: "[y] Approve", Detail: label},
		{ID: "deny", Label: "[n] Deny", Detail: "Block tool execution"},
	}
	m.pickerCursor = 0
}

// approvalPreviewText renders bounded human-review detail for an approval
// request (summary, preview, and unified diff where available).
func approvalPreviewText(req tools.ApprovalRequest) string {
	var parts []string
	if p := strings.TrimSpace(req.Preview); p != "" {
		parts = append(parts, "Preview: "+p)
	}
	if d := strings.TrimSpace(req.Diff); d != "" {
		parts = append(parts, "Diff:\n"+d)
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.Join(parts, "\n\n")
	const maxApprovalModalChars = 6000
	if len(text) > maxApprovalModalChars {
		cut := text[:maxApprovalModalChars]
		for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 {
			cut = cut[:len(cut)-1]
		}
		text = cut + "\n... [approval detail truncated]"
	}
	return text
}

func denyApproval(ch chan<- bool) {
	if ch == nil {
		return
	}
	select {
	case ch <- false:
	default:
	}
}

func (m *Model) resolvePendingApprovals(approved bool) {
	for _, ap := range m.approvalQueue {
		if ap.ReplyCh == nil {
			continue
		}
		select {
		case ap.ReplyCh <- approved:
		default:
		}
	}
	m.approvalQueue = nil
}

// clearPendingApprovals denies and removes stale approval requests when an
// agent run or async command ends, including cancellation while a prompt is open.
func (m *Model) clearPendingApprovals() {
	hadPending := len(m.approvalQueue) > 0
	wasApprovalPicker := m.pickerKind == PickerApproval
	m.resolvePendingApprovals(false)
	if wasApprovalPicker {
		m.pickerKind = PickerNone
		m.pickerItems = nil
		m.pickerCursor = 0
		m.pickerQuery = ""
		m.pendingAdmin = false
	}
	if hadPending || wasApprovalPicker {
		m.refreshViewport(false)
	}
}

func (m *Model) openModelPicker() tea.Cmd {
	items := modelPickerItems(m)
	m.openPicker(PickerModel, items, false)
	if idx := findModelPickerIndex(items, m.activeProvider, m.activeModel); idx >= 0 {
		m.pickerCursor = idx
	}
	return m.maybeRefreshModelsCmd()
}

// findModelPickerIndex returns the row index for a provider/model pair, or -1
// when it is not present in the current (possibly filtered) picker list.
func findModelPickerIndex(items []PickerItem, providerName, model string) int {
	for i, item := range items {
		if item.Model != model {
			continue
		}
		if item.Provider == providerName || providerName == "" || item.Provider == "" {
			return i
		}
	}
	return -1
}

// refreshModelPickerItems re-applies the active search filter over the current
// catalog and restores the cursor to the preferred item when it still matches.
func (m *Model) refreshModelPickerItems(preferredProvider, preferredModel string) {
	items := filterModelPickerItems(modelPickerItems(m), m.pickerQuery)
	m.pickerItems = items
	m.pickerCursor = 0
	if idx := findModelPickerIndex(items, preferredProvider, preferredModel); idx >= 0 {
		m.pickerCursor = idx
	}
}

func (m *Model) setModelPickerQuery(query string) {
	m.pickerQuery = query
	providerName, model := "", ""
	if strings.TrimSpace(query) == "" {
		providerName, model = m.activeProvider, m.activeModel
	}
	m.refreshModelPickerItems(providerName, model)
}

func (m *Model) maybeRefreshModelsCmd() tea.Cmd {
	if m.opts.RefreshModels == nil || m.refreshingModels {
		return nil
	}
	if !m.lastModelsRefresh.IsZero() && m.now().Sub(m.lastModelsRefresh) < 30*time.Second {
		return nil
	}
	return m.refreshModelsCmd(false)
}

func (m *Model) refreshModelsCmd(manual bool) tea.Cmd {
	if m.opts.RefreshModels == nil || m.refreshingModels {
		return nil
	}
	m.refreshingModels = true
	activeProvider := m.activeProvider
	activeModel := m.activeModel
	cfg := m.opts.Config
	version := m.modelCatalogVersion
	refresh := m.opts.RefreshModels
	ctx := m.parentContext()
	return func() tea.Msg {
		models, windows, err := refresh(ctx, cfg, activeProvider, activeModel)
		return ModelsRefreshedMsg{
			Models:         models,
			ContextWindows: windows,
			Err:            err,
			Manual:         manual,
			Version:        version,
		}
	}
}

func (m *Model) modelsRefreshTickCmd() tea.Cmd {
	if m.opts.RefreshModels == nil {
		return nil
	}
	interval := m.opts.ModelRefreshInterval
	if interval <= 0 {
		interval = time.Minute
	}
	return tea.Tick(interval, func(time.Time) tea.Msg {
		return modelsRefreshTickMsg{}
	})
}

func detectedThinkingFromOptions(options []ModelOption) map[string]config.DetectedThinking {
	var detected map[string]config.DetectedThinking
	for _, option := range options {
		if option.Thinking == nil {
			continue
		}
		model := strings.TrimSpace(option.Model)
		if model == "" {
			continue
		}
		if detected == nil {
			detected = make(map[string]config.DetectedThinking)
		}
		entry := *option.Thinking
		entry.Options = append([]string(nil), entry.Options...)
		detected[model] = entry
	}
	return detected
}

func (m *Model) applyModelsRefresh(ev ModelsRefreshedMsg) {
	if len(ev.ContextWindows) > 0 {
		merged := make(map[string]int, len(m.opts.Config.DetectedContextWindows)+len(ev.ContextWindows))
		for id, limit := range m.opts.Config.DetectedContextWindows {
			if strings.TrimSpace(id) != "" && limit > 0 {
				merged[id] = limit
			}
		}
		for id, limit := range ev.ContextWindows {
			if strings.TrimSpace(id) != "" && limit > 0 {
				merged[strings.TrimSpace(id)] = limit
			}
		}
		m.opts.Config.DetectedContextWindows = merged
		if m.opts.Agent != nil {
			m.opts.Agent.SetDetectedContextWindows(merged)
		}
	}
	if len(ev.Models) > 0 {
		detected := detectedThinkingFromOptions(ev.Models)
		m.opts.Config.DetectedThinking = detected
		if m.opts.Agent != nil {
			m.opts.Agent.SetDetectedThinking(detected)
		}
	}
	m.lastModelsRefresh = m.now()

	added, removed, activeNotice, activeNoticeIsError := m.updateModelCatalog(ev.Models)

	if m.opts.Agent != nil {
		m.maxContext = m.opts.Agent.EffectiveMaxContextTokens(m.activeModel)
	} else {
		m.maxContext = m.opts.Config.EffectiveContextWindow(m.activeModel, m.maxContext)
	}
	if !m.thinkingLevelAvailable(m.thinkingLevel) {
		if levels := m.availableThinkingLevels(); len(levels) > 0 {
			m.setThinkingLevel(levels[0])
		}
	}

	switch {
	case ev.Manual && ev.Err != nil && len(ev.Models) > 0:
		m.appendNotice("Model sync failed; using cached catalog: "+ev.Err.Error(), true)
	case ev.Manual && ev.Err != nil:
		m.appendNotice("Model refresh failed: "+ev.Err.Error(), true)
	case ev.Manual:
		m.appendNotice(fmt.Sprintf("Models refreshed: %d available.", len(m.opts.Models)), false)
	case ev.Err == nil && (len(added) > 0 || len(removed) > 0):
		var changes []string
		if len(added) > 0 {
			preview := added
			if len(preview) > 3 {
				preview = preview[:3]
			}
			suffix := ""
			if len(added) > len(preview) {
				suffix = fmt.Sprintf(", +%d more", len(added)-len(preview))
			}
			changes = append(changes, fmt.Sprintf("+%d new: %s%s", len(added), strings.Join(preview, ", "), suffix))
		}
		if len(removed) > 0 {
			preview := removed
			if len(preview) > 3 {
				preview = preview[:3]
			}
			suffix := ""
			if len(removed) > len(preview) {
				suffix = fmt.Sprintf(", +%d more", len(removed)-len(preview))
			}
			changes = append(changes, fmt.Sprintf("-%d removed: %s%s", len(removed), strings.Join(preview, ", "), suffix))
		}
		m.appendNotice(fmt.Sprintf("Model catalog updated: %d models (%s).", len(m.opts.Models), strings.Join(changes, ", ")), false)
	}
	if activeNotice != "" {
		m.appendNotice(activeNotice, activeNoticeIsError)
	}
	m.refreshViewport(true)
}

// updateModelCatalog replaces the picker options with the latest live catalog,
// reporting added/removed models and switching away from a removed active
// model. Empty updates leave the current options untouched.
func (m *Model) updateModelCatalog(models []ModelOption) (added, removed []string, activeNotice string, activeNoticeIsError bool) {
	if len(models) == 0 {
		return nil, nil, "", false
	}
	oldSet := make(map[string]bool, len(m.opts.Models))
	for _, opt := range m.opts.Models {
		oldSet[opt.Provider+"\x00"+opt.Model] = true
	}
	models = append([]ModelOption(nil), models...)
	newSet := make(map[string]bool, len(models))
	for _, opt := range models {
		key := opt.Provider + "\x00" + opt.Model
		newSet[key] = true
		if !oldSet[key] {
			added = append(added, opt.Model)
		}
	}
	seenRemoved := make(map[string]bool)
	for _, opt := range m.opts.Models {
		key := opt.Provider + "\x00" + opt.Model
		if !newSet[key] && !seenRemoved[opt.Model] {
			seenRemoved[opt.Model] = true
			removed = append(removed, opt.Model)
		}
	}
	m.opts.Models = models
	activeNotice, activeNoticeIsError = m.reconcileActiveModel(models)
	if m.pickerKind == PickerModel {
		selectedProvider, selectedModel := m.activeProvider, m.activeModel
		if m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
			prevProvider := m.pickerItems[m.pickerCursor].Provider
			prevModel := m.pickerItems[m.pickerCursor].Model
			if modelOptionExists(models, prevProvider, prevModel) {
				selectedProvider, selectedModel = prevProvider, prevModel
			}
		}
		m.refreshModelPickerItems(selectedProvider, selectedModel)
	}
	return added, removed, activeNotice, activeNoticeIsError
}

func modelOptionExists(models []ModelOption, providerName, model string) bool {
	for _, opt := range models {
		if opt.Model != model {
			continue
		}
		if providerName == "" || opt.Provider == "" || opt.Provider == providerName {
			return true
		}
	}
	return false
}

func (m *Model) reconcileActiveModel(models []ModelOption) (string, bool) {
	if m.activeModel == "" || len(models) == 0 {
		return "", false
	}
	if modelOptionExists(models, m.activeProvider, m.activeModel) {
		return "", false
	}
	fallback := models[0]
	for _, opt := range models {
		if m.activeProvider != "" && opt.Provider == m.activeProvider {
			fallback = opt
			break
		}
	}
	previous := m.activeModel
	if err := m.selectModel(fallback.Provider, fallback.Model); err != nil {
		return fmt.Sprintf("Active model %s is no longer available; failed to switch: %v", previous, err), true
	}
	return fmt.Sprintf("Active model %s is no longer available; switched to %s.", previous, m.activeModel), false
}
func (m *Model) applyPickerSelection(item PickerItem) {
	kind := m.pickerKind
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pickerQuery = ""
	m.pendingAdmin = false

	switch kind {
	case PickerModel:
		if item.Model != "" {
			if err := m.selectModel(item.Provider, item.Model); err != nil {
				m.appendNotice("Model switch failed: "+err.Error(), true)
			} else {
				m.appendNotice(fmt.Sprintf("Switched model to %s (%s)", m.activeModel, nonEmptyOr(m.activeProvider, "default")), false)
			}
		}
	case PickerThinking:
		m.setThinkingLevel(item.Thinking)
		m.appendNotice(fmt.Sprintf("Thinking level set to %s", FormatThinkLabel(m.thinkingLevel)), false)
	case PickerMode:
		mode := item.Mode
		if mode == "" {
			if parsed, ok := tools.ParsePermissionMode(strings.TrimPrefix(item.ID, "mode-")); ok {
				mode = parsed
			}
		}
		if mode != "" {
			m.requestPermissionMode(mode)
		}
	case PickerSessions:
		if err := m.switchSession(item.ID); err != nil {
			m.appendNotice("Failed to load session: "+err.Error(), true)
		} else {
			m.appendNotice(fmt.Sprintf("Loaded session %s", item.ID), false)
		}
	}
	m.refreshViewport(true)
}

// requestPermissionMode switches permission mode, requiring explicit user
// confirmation before entering Admin mode from any other mode.
func (m *Model) requestPermissionMode(mode tools.PermissionMode) {
	if mode == tools.ModeAdmin && m.permissionMode != tools.ModeAdmin {
		m.openPicker(PickerApproval, []PickerItem{
			{ID: "confirm-admin", Label: "[y] Enable Admin Mode", Detail: "Bypasses project boundary & confirmation prompts"},
			{ID: "cancel-admin", Label: "[n] Keep Current Mode", Detail: "Cancel Admin mode"},
		}, true)
		return
	}
	m.setPermissionMode(mode)
	m.appendNotice("Permission mode set to "+FormatModeLabel(mode), false)
}

func (m *Model) setThinkingLevel(level provider.ThinkingLevel) {
	if level == "" {
		level = provider.ThinkingNone
	}
	m.thinkingLevel = level
	if m.opts.Agent != nil {
		m.opts.Agent.SetThinkingLevel(level)
	}
}

// selectModel switches the active provider adapter (when it changes) and model
// ID without discarding conversation history. It is atomic: a provider build
// failure leaves the current provider and model untouched.
func (m *Model) selectModel(providerName, model string) error {
	model = strings.TrimSpace(model)
	providerName = strings.TrimSpace(providerName)
	if model == "" {
		return nil
	}
	if providerName == "" {
		providerName = m.activeProvider
	}
	var p provider.Provider
	if providerName != m.activeProvider {
		var err error
		p, err = provider.BuildFromConfig(m.opts.Config, providerName, nil)
		if err != nil {
			return err
		}
	}
	if m.opts.Agent != nil {
		if err := m.opts.Agent.SelectModel(provider.ModelRef{Provider: providerName, Model: model}, p); err != nil {
			return err
		}
	}
	m.activeModel = model
	if providerName != "" {
		m.activeProvider = providerName
	}
	if m.opts.Agent != nil {
		m.maxContext = m.opts.Agent.EffectiveMaxContextTokens(model)
	} else {
		m.maxContext = m.opts.Config.EffectiveContextWindow(model, m.maxContext)
	}
	// Keep the selected thinking level valid for the new model's detected
	// capabilities instead of leaving a level the model cannot honor.
	if !m.thinkingLevelAvailable(m.thinkingLevel) {
		m.setThinkingLevel(m.availableThinkingLevels()[0])
	}
	return nil
}

// cyclePermissionMode rotates Plan -> Normal -> YOLO (Shift+Tab).
func (m *Model) cyclePermissionMode() {
	var next tools.PermissionMode
	switch m.permissionMode {
	case tools.ModePlan:
		next = tools.ModeNormal
	case tools.ModeNormal:
		next = tools.ModeYOLO
	case tools.ModeYOLO:
		next = tools.ModePlan
	case tools.ModeAdmin:
		next = tools.ModePlan
	default:
		next = tools.ModeNormal
	}
	m.setPermissionMode(next)
}

func (m *Model) setPermissionMode(mode tools.PermissionMode) {
	m.permissionMode = mode
	if m.opts.Agent != nil {
		m.opts.Agent.SetPermissionMode(mode)
	}
}

// cycleThinkingLevel rotates through the levels auto-detected for the active
// model (Alt+T).
func (m *Model) cycleThinkingLevel() {
	levels := m.availableThinkingLevels()
	if len(levels) == 0 {
		return
	}
	nextIdx := 0
	for i, lvl := range levels {
		if lvl == m.thinkingLevel {
			nextIdx = (i + 1) % len(levels)
			break
		}
	}
	m.setThinkingLevel(levels[nextIdx])
}

// openThinkingPicker opens the interactive thinking-level selector populated
// from the active model's auto-detected capabilities, with the cursor starting
// on the current level.
func (m *Model) openThinkingPicker() {
	items := thinkingPickerItems(m)
	m.openPicker(PickerThinking, items, false)
	for i, item := range items {
		if item.Thinking == m.thinkingLevel {
			m.pickerCursor = i
			break
		}
	}
}

// toggleLatestCollapsible toggles expand/collapse on the most recent thinking
// or tool block (Ctrl+O).
func (m *Model) toggleLatestCollapsible() {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].Kind == BlockThinking || m.blocks[i].Kind == BlockTool {
			expand := !m.blocks[i].Expanded
			for j := range m.blocks {
				if m.blocks[j].Kind == BlockTool || m.blocks[j].Kind == BlockThinking {
					m.blocks[j].Expanded = false
				}
			}
			m.blocks[i].Expanded = expand
			return
		}
	}
}

// toggleLatestThinking remains available even after tool blocks are added.
func (m *Model) toggleLatestThinking() {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].Kind == BlockThinking {
			m.blocks[i].Expanded = !m.blocks[i].Expanded
			return
		}
	}
}

func providerErrorHint(err error) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Sprintf("DNS lookup failed for %s. Check your network and configured DNS resolver, then retry.", dnsErr.Name)
	}
	if err != nil && strings.Contains(err.Error(), "HTTP 504") {
		return "The provider timed out. Apollo retries the request automatically when safe; if it continues, retry or choose another model. Completed tool changes are not undone."
	}
	return ""
}

func (m *Model) submitInput() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(m.input.Value())
	if raw == "" {
		return m, nil
	}
	m.input.Reset()
	m.clearAutocomplete()

	if strings.HasPrefix(raw, "/") {
		return m.executeSlashCommand(raw)
	}
	if m.connectDetecting {
		m.appendNotice("Detecting provider models… Press Esc after it finishes or wait a moment.", false)
		m.refreshViewport(true)
		return m, nil
	}

	if m.agentRunning {
		if q := m.effectiveQueue(); q != nil {
			m.runSeq++
			id := fmt.Sprintf("q-%d", m.runSeq)
			if q.Enqueue(id, raw) {
				m.blocks = append(m.blocks, ChatBlock{
					ID:        "blk-" + id,
					Kind:      BlockQueued,
					Title:     "Queued",
					Content:   raw,
					QueuedID:  id,
					StartedAt: m.now(),
				})
				m.queuedBlockBy[id] = len(m.blocks) - 1
				// The agent may have drained this prompt in the meantime; in
				// that case show it immediately as a normal user message.
				m.promoteDrainedQueued()
				m.refreshViewport(true)
			}
		}
		return m, nil
	}

	if m.commandRunning {
		m.appendNotice("A command is still running. Press Esc to cancel it before sending a prompt.", true)
		m.refreshViewport(true)
		return m, nil
	}

	if m.opts.Agent == nil {
		m.appendNotice("No agent is configured for this session.", true)
		m.refreshViewport(true)
		return m, nil
	}
	if m.eventSender == nil {
		// Standalone component use without a runner: echo the prompt without
		// launching a run whose events could never reach the UI.
		m.appendUserBlock(raw)
		m.refreshViewport(true)
		return m, nil
	}
	m.StartAgentRun(m.parentContext(), raw, m.eventSender)
	return m, m.spinnerTickCmd()
}

// assistantLabel returns the name shown on assistant responses and loading
// indicators. The actual active model is displayed instead of a generic app
// name so users can always see which model answered.
func (m *Model) assistantLabel() string {
	return nonEmptyOr(strings.TrimSpace(m.activeModel), "Assistant")
}

func (m *Model) spinnerTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func (m *Model) appendUserBlock(content string) {
	for i := range m.blocks {
		if m.blocks[i].Kind == BlockTool || m.blocks[i].Kind == BlockThinking {
			m.blocks[i].Expanded = false
		}
	}
	m.blocks = append(m.blocks, ChatBlock{
		ID:        m.newBlockID("u"),
		Kind:      BlockUser,
		Title:     "You",
		Content:   content,
		StartedAt: m.now(),
	})
}

// applySlashActionOutcome applies a command result on the UI goroutine. It is
// shared by synchronous and asynchronous slash command paths.
func (m *Model) applySlashActionOutcome(out SlashActionOutcome, err error) tea.Cmd {
	if err != nil {
		if errors.Is(err, context.Canceled) {
			m.appendNotice("Command canceled.", false)
		} else {
			m.appendNotice("Command error: "+err.Error(), true)
		}
		m.refreshViewport(true)
		return nil
	}
	if out.ClearChat {
		m.blocks = nil
		m.toolBlockByID = make(map[string]int)
		m.queuedBlockBy = make(map[string]int)
		m.activeStreamID = ""
		m.activeThinkID = ""
		m.resetUsageTracking()
	}
	if out.NewSessionID != "" {
		m.sessionID = out.NewSessionID
		if out.NewTitle != "" {
			m.sessionTitle = out.NewTitle
		}
	}
	if out.ReplacePins {
		m.setPins(out.Pins)
	}
	if out.NewMode != "" {
		m.setPermissionMode(out.NewMode)
	}
	if out.NewProvider != "" {
		m.activeProvider = out.NewProvider
	}
	if out.NewModel != "" {
		m.activeModel = out.NewModel
		if m.opts.Agent != nil {
			m.opts.Agent.SetModel(out.NewModel)
		}
	}
	if out.NewThinking != "" {
		m.setThinkingLevel(out.NewThinking)
	}
	if out.MaxTokens > 0 {
		m.maxContext = out.MaxTokens
	}
	if out.UsedTokens > 0 || out.ClearChat {
		m.usedContext = out.UsedTokens
	}
	if out.Notice != "" {
		m.appendNotice(out.Notice, out.IsError)
	}
	var refreshCmd tea.Cmd
	if out.OpenPicker != PickerNone {
		m.openPicker(out.OpenPicker, out.PickerItems, out.PendingAdmin)
		switch out.OpenPicker {
		case PickerThinking:
			for i, item := range out.PickerItems {
				if item.Thinking == m.thinkingLevel {
					m.pickerCursor = i
					break
				}
			}
		case PickerModel:
			for i, item := range out.PickerItems {
				if item.Model == m.activeModel &&
					(item.Provider == "" || m.activeProvider == "" || item.Provider == m.activeProvider) {
					m.pickerCursor = i
					break
				}
			}
			refreshCmd = m.maybeRefreshModelsCmd()
		}
	}
	if out.OpenConnectForm {
		m.openConnectForm()
	}
	if out.PendingConnect != nil {
		if m.opts.DetectModels == nil {
			m.appendNotice("Connect failed: model auto-detection is unavailable.", true)
		} else {
			m.connectDetecting = true
			m.appendNotice("Detecting models for provider "+out.PendingConnect.Name+"…", false)
			refreshCmd = m.startConnectDetection(out.PendingConnect, false)
		}
	}
	if out.RefreshModels {
		if cmd := m.refreshModelsCmd(true); cmd != nil {
			if out.Notice == "" && out.PendingConnect == nil {
				m.appendNotice("Refreshing model catalog…", false)
			}
			refreshCmd = cmd
		} else {
			m.appendNotice("Model refresh is not configured or already running.", true)
		}
	}
	m.refreshViewport(true)
	if out.Quit {
		m.quitting = true
		return tea.Quit
	}
	return refreshCmd
}

func (m *Model) executeSlashCommand(raw string) (tea.Model, tea.Cmd) {
	if m.slashHandler != nil {
		if m.defaultSlashHandler && m.eventSender != nil && isAsyncSlashCommand(raw) {
			return m.startAsyncSlashCommand(raw)
		}
		out, err := m.slashHandler(m.parentContext(), raw, m)
		return m, m.applySlashActionOutcome(out, err)
	}

	parts := strings.Fields(raw)
	cmdName := strings.ToLower(parts[0])
	switch cmdName {
	case "/new", "/clear":
		m.blocks = nil
		m.toolBlockByID = make(map[string]int)
		m.queuedBlockBy = make(map[string]int)
		m.activeStreamID = ""
		m.activeThinkID = ""
		m.usedContext = 0
		m.appendNotice("Started a new session.", false)
	case "/connect":
		rest := strings.TrimSpace(strings.TrimPrefix(raw, parts[0]))
		return m, m.applySlashActionOutcome(cmdConnect(m, rest), nil)
	case "/model":
		if len(parts) > 1 && isModelRefreshArg(parts[1]) {
			if cmd := m.refreshModelsCmd(true); cmd != nil {
				m.appendNotice("Refreshing model catalog…", false)
				m.refreshViewport(true)
				return m, cmd
			}
			m.appendNotice("Model refresh is not configured or already running.", true)
			break
		}
		m.refreshViewport(true)
		return m, m.openModelPicker()
	case "/mode":
		if len(parts) > 1 {
			if parsed, ok := tools.ParsePermissionMode(parts[1]); ok {
				m.requestPermissionMode(parsed)
			} else {
				m.appendNotice("Unknown mode: "+parts[1]+" (use plan|normal|yolo|admin)", true)
			}
		} else {
			m.openPicker(PickerMode, []PickerItem{
				{ID: "mode-plan", Label: "Plan", Detail: "Read-only planning", Mode: tools.ModePlan},
				{ID: "mode-normal", Label: "Normal", Detail: "Prompt before mutations", Mode: tools.ModeNormal},
				{ID: "mode-yolo", Label: "YOLO", Detail: "Auto-allow project file edits; shell asks approval", Mode: tools.ModeYOLO},
				{ID: "mode-admin", Label: "Admin", Detail: "Unrestricted access", Mode: tools.ModeAdmin},
			}, false)
		}
	case "/think":
		rest := strings.TrimSpace(strings.TrimPrefix(raw, parts[0]))
		if rest == "" {
			m.openThinkingPicker()
			break
		}
		level, ok := parseThinkingArg(rest)
		if !ok {
			m.appendNotice(fmt.Sprintf("Unknown thinking level %q. Use /think to choose from detected levels.", rest), true)
		} else if !m.thinkingLevelAvailable(level) {
			m.appendNotice(fmt.Sprintf("Thinking level %s is not available for %s.", FormatThinkLabel(level), nonEmptyOr(m.activeModel, "active model")), true)
		} else {
			m.setThinkingLevel(level)
			m.appendNotice("Thinking level set to "+FormatThinkLabel(m.thinkingLevel), false)
		}
	default:
		m.appendNotice("Slash command "+raw+" queued for handler.", false)
	}
	m.refreshViewport(true)
	return m, nil
}

func (m *Model) effectiveQueue() *agent.PromptQueue {
	if m.opts.Queue != nil {
		return m.opts.Queue
	}
	return nil
}

func (m *Model) popLastQueuedToInput() bool {
	q := m.effectiveQueue()
	if q == nil {
		return false
	}
	popped, ok := q.PopLast()
	if !ok {
		return false
	}
	m.input.SetValue(popped.Content)
	m.input.CursorEnd()
	m.syncPromptQueueVisuals()
	m.updateAutocomplete()
	return true
}

// syncPromptQueueVisuals reconciles [Queued] badges in the chat log with the
// current PromptQueue snapshot without disturbing completed blocks.
func (m *Model) syncPromptQueueVisuals() {
	var snap []agent.QueuedPrompt
	if q := m.effectiveQueue(); q != nil {
		snap = q.Snapshot()
	}

	activeIDs := make(map[string]bool, len(snap))
	for _, qp := range snap {
		activeIDs[qp.ID] = true
		if idx, exists := m.queuedBlockBy[qp.ID]; exists && idx < len(m.blocks) {
			m.blocks[idx].Content = qp.Content
			m.blocks[idx].Kind = BlockQueued
			continue
		}
		b := ChatBlock{
			ID:        "blk-" + qp.ID,
			Kind:      BlockQueued,
			Title:     "Queued",
			Content:   qp.Content,
			QueuedID:  qp.ID,
			StartedAt: m.now(),
		}
		m.blocks = append(m.blocks, b)
		m.queuedBlockBy[qp.ID] = len(m.blocks) - 1
	}

	// Remove blocks whose queued items were dequeued or popped.
	filtered := make([]ChatBlock, 0, len(m.blocks))
	for _, b := range m.blocks {
		if b.Kind == BlockQueued && !activeIDs[b.QueuedID] {
			continue
		}
		filtered = append(filtered, b)
	}
	if len(filtered) != len(m.blocks) {
		m.blocks = filtered
		m.rebuildBlockIndexes()
	}
}

func (m *Model) rebuildBlockIndexes() {
	m.toolBlockByID = make(map[string]int)
	m.queuedBlockBy = make(map[string]int)
	for i, b := range m.blocks {
		if b.ToolCallID != "" {
			m.toolBlockByID[b.ToolCallID] = i
		}
		if b.QueuedID != "" {
			m.queuedBlockBy[b.QueuedID] = i
		}
	}
}

func (m *Model) handleAgentEvent(ev agent.Event) {
	now := m.now()
	switch ev.Type {
	case agent.EventThinkingDelta:
		if ev.Delta != "" {
			m.runThinkingReceived = true
		}
		if m.activeThinkID == "" {
			m.activeThinkID = m.newBlockID("th")
			m.blocks = append(m.blocks, ChatBlock{
				ID:        m.activeThinkID,
				Kind:      BlockThinking,
				Title:     "Thinking",
				Expanded:  false,
				Running:   true,
				StartedAt: now,
			})
		}
		idx := m.findBlockIndex(m.activeThinkID)
		if idx >= 0 {
			m.blocks[idx].Content += ev.Delta
			m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
		}

	case agent.EventThinkingDone:
		if ev.Thinking != nil && ev.Thinking.Text != "" {
			m.runThinkingReceived = true
			if m.activeThinkID == "" {
				m.activeThinkID = m.newBlockID("th")
				m.blocks = append(m.blocks, ChatBlock{ID: m.activeThinkID, Kind: BlockThinking, Title: "Thinking", StartedAt: now})
			}
		}
		if m.activeThinkID != "" {
			idx := m.findBlockIndex(m.activeThinkID)
			if idx >= 0 {
				if ev.Thinking != nil && ev.Thinking.Text != "" {
					m.blocks[idx].Content = ev.Thinking.Text
				}
				m.blocks[idx].Running = false
				m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
			}
			m.activeThinkID = ""
		}

	case agent.EventTextDelta:
		if ev.Delta != "" {
			m.runTextReceived = true
		}
		// Finalize any open thinking block when assistant text starts.
		if m.activeThinkID != "" {
			tIdx := m.findBlockIndex(m.activeThinkID)
			if tIdx >= 0 {
				m.blocks[tIdx].Running = false
				m.blocks[tIdx].Elapsed = now.Sub(m.blocks[tIdx].StartedAt)
			}
			m.activeThinkID = ""
		}
		if m.activeStreamID == "" {
			m.activeStreamID = m.newBlockID("as")
			m.blocks = append(m.blocks, ChatBlock{
				ID:        m.activeStreamID,
				Kind:      BlockAssistant,
				Title:     m.assistantLabel(),
				Running:   true,
				StartedAt: now,
			})
		}
		idx := m.findBlockIndex(m.activeStreamID)
		if idx >= 0 {
			m.blocks[idx].Content += ev.Delta
		}

	case agent.EventToolPreparing:
		m.appendNotice("Receiving a tool request from the provider; execution has not started yet.", false)

	case agent.EventToolStart:
		if m.activeStreamID != "" {
			if idx := m.findBlockIndex(m.activeStreamID); idx >= 0 {
				m.blocks[idx].Running = false
				if !m.blocks[idx].StartedAt.IsZero() {
					m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
				}
			}
		}
		m.activeStreamID = ""
		if ev.ToolCall != nil {
			id := ev.ToolCall.ID
			if id == "" {
				id = m.newBlockID("tc")
			}
			b := ChatBlock{
				ID:         "tool-" + id,
				Kind:       BlockTool,
				Title:      ev.ToolCall.Name,
				Content:    string(ev.ToolCall.Arguments),
				Expanded:   false,
				Running:    true,
				StartedAt:  now,
				ToolCallID: id,
			}
			m.blocks = append(m.blocks, b)
			m.toolBlockByID[id] = len(m.blocks) - 1
		}

	case agent.EventToolEnd:
		if ev.ToolCall != nil {
			idx, ok := m.toolBlockByID[ev.ToolCall.ID]
			if !ok {
				idx = m.findBlockIndex("tool-" + ev.ToolCall.ID)
			}
			if idx >= 0 {
				m.blocks[idx].Running = false
				m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
				if ev.Result != nil {
					m.blocks[idx].IsError = ev.Result.IsError
					m.blocks[idx].Summary = ev.Result.Summary
					m.blocks[idx].Diff = ev.Result.Diff
					m.blocks[idx].Content = ev.Result.Output
				}
			}
		}

	case agent.EventUsage:
		if ev.Usage != nil {
			u := *ev.Usage
			m.recordModelUsage(m.activeModel, u)
			used := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens + u.ReasoningTokens
			if used > 0 {
				m.usedContext = used
			}
		}

	case agent.EventCompact:
		m.appendNotice("Context compacted.", false)

	case agent.EventDiagnostic:
		text := ev.Summary
		if text == "" && ev.Kind != "" {
			text = ev.Kind
		}
		if text == "" {
			text = "Diagnostic"
		}
		if ev.Summary == "" && ev.Err != nil {
			text += ": " + ev.Err.Error()
		}
		if hint := providerErrorHint(ev.Err); hint != "" {
			text += "\n" + hint
		}
		m.appendNotice(text, ev.Kind != "stream_retry")

	case agent.EventVerify:
		content := ev.Summary
		if strings.TrimSpace(ev.Output) != "" {
			content += "\n" + ev.Output
		}
		m.appendNotice(content, ev.IsError)

	case agent.EventCanceled:
		m.finishRunningBlocks()
		m.appendNotice("Operation canceled.", false)

	case agent.EventError:
		m.finishRunningBlocks()
		if ev.Err != nil {
			text := "Error: " + ev.Err.Error()
			if hint := providerErrorHint(ev.Err); hint != "" {
				text += "\n" + hint
			}
			m.appendNotice(text, true)
		}
	}
}

func (m *Model) finishRunningBlocks() {
	now := m.now()
	for i := range m.blocks {
		if m.blocks[i].Running {
			m.blocks[i].Running = false
			if !m.blocks[i].StartedAt.IsZero() {
				m.blocks[i].Elapsed = now.Sub(m.blocks[i].StartedAt)
			}
		}
	}
	m.activeStreamID = ""
	m.activeThinkID = ""
}

func (m *Model) appendNotice(text string, isError bool) {
	kind := BlockInfo
	if isError {
		kind = BlockError
	}
	m.blocks = append(m.blocks, ChatBlock{
		ID:        m.newBlockID("n"),
		Kind:      kind,
		Content:   text,
		IsError:   isError,
		StartedAt: m.now(),
	})
}

func (m *Model) findBlockIndex(id string) int {
	for i := range m.blocks {
		if m.blocks[i].ID == id {
			return i
		}
	}
	return -1
}

// StartAgentRun launches agent.Run asynchronously and bridges events into
// Bubble Tea through send. It is a no-op when no agent or event sender is
// configured, the prompt is empty, or a run is already active.
func (m *Model) StartAgentRun(ctx context.Context, prompt string, send func(tea.Msg)) {
	lc := m.ensureLifecycle()
	if lc.shuttingDown.Load() || m.opts.Agent == nil || send == nil || strings.TrimSpace(prompt) == "" || m.agentRunning || m.commandRunning {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ag := m.opts.Agent
	runCtx, cancel := context.WithCancel(ctx)
	m.generation++
	gen := m.generation
	m.activeGeneration = gen
	m.cancelRun = cancel
	m.agentRunning = true
	m.runThinkingRequested = m.thinkingLevel != "" && m.thinkingLevel != provider.ThinkingNone
	m.runThinkingReceived = false
	m.runTextReceived = false
	m.runStartedAt = m.now()
	m.spinnerFrame = 0
	// Route tool permission requests through the TUI approval queue.
	ag.SetApprovalFunc(m.makeApprovalFunc(send, gen))

	m.maybeUpdateSessionTitle(prompt)
	m.appendUserBlock(prompt)
	m.refreshViewport(true)

	lc.activeWG.Add(1)
	go func() {
		defer lc.activeWG.Done()
		defer cancel()
		finalText, err := ag.Run(runCtx, prompt, func(ev agent.Event) {
			if lc.shuttingDown.Load() {
				return
			}
			send(AgentEventMsg{Generation: gen, Event: ev})
		})
		if lc.shuttingDown.Load() {
			return
		}
		send(AgentRunDoneMsg{Generation: gen, FinalText: finalText, Err: err})
	}()
}

// promoteDrainedQueued converts [Queued] blocks that the agent drained for
// mid-stream steering into regular user blocks. Blocks removed by Up-pop are
// already deleted by syncPromptQueueVisuals and never reach this path.
func (m *Model) promoteDrainedQueued() {
	q := m.effectiveQueue()
	if q == nil {
		return
	}
	live := make(map[string]bool)
	for _, qp := range q.Snapshot() {
		live[qp.ID] = true
	}
	changed := false
	for i := range m.blocks {
		b := &m.blocks[i]
		if b.Kind == BlockQueued && b.QueuedID != "" && !live[b.QueuedID] {
			b.Kind = BlockUser
			b.Title = "You"
			b.QueuedID = ""
			changed = true
		}
	}
	if changed {
		m.rebuildBlockIndexes()
	}
}

// flushQueuedAfterRun starts a follow-up run for steering prompts enqueued
// after the agent's final queue check, so they are never stranded. It reports
// whether a new run was started.
func (m *Model) flushQueuedAfterRun() bool {
	q := m.effectiveQueue()
	if q == nil || q.Len() == 0 || m.opts.Agent == nil || m.eventSender == nil {
		return false
	}
	items := q.DequeueAll()
	if len(items) == 0 {
		return false
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		if text := strings.TrimSpace(it.Content); text != "" {
			parts = append(parts, text)
		}
	}
	combined := strings.Join(parts, "\n\n")
	m.syncPromptQueueVisuals()
	if combined == "" {
		return false
	}
	before := m.agentRunning
	m.StartAgentRun(m.parentContext(), combined, m.eventSender)
	return !before && m.agentRunning
}

func (m *Model) cancelActiveRun() {
	if m.cancelRun != nil {
		m.cancelRun()
	}
	if m.commandCancel != nil {
		m.commandCancel()
	}
}

func (m *Model) updateAutocomplete() {
	val := m.input.Value()
	cursor := byteOffsetFromLineCol(val, m.input.Line(), m.input.LineInfo().ColumnOffset)
	kind, cands, start, end := DetectAutocomplete(val, cursor, m.projectFiles, m.commands, 8)
	m.acKind = kind
	m.acCandidates = cands
	m.acStart = start
	m.acEnd = end
	if m.acCursor >= len(m.acCandidates) {
		m.acCursor = 0
	}
}

func (m *Model) hasExactSlashAutocomplete() bool {
	if m.acKind != AutocompleteCommand || len(m.acCandidates) == 0 {
		return false
	}
	typed := strings.TrimSpace(m.input.Value())
	if typed == "" {
		return false
	}
	for _, cand := range m.acCandidates {
		if strings.EqualFold(strings.TrimSpace(cand.Value), typed) {
			return true
		}
	}
	return false
}

func (m *Model) acceptAutocomplete(cand AutocompleteCandidate) {
	val := m.input.Value()
	updated, _ := ApplyAutocomplete(val, m.acStart, m.acEnd, cand)
	m.input.SetValue(updated)
	m.input.CursorEnd()
	m.clearAutocomplete()
}

func (m *Model) clearAutocomplete() {
	m.acKind = AutocompleteNone
	m.acCandidates = nil
	m.acCursor = 0
	m.acStart = 0
	m.acEnd = 0
}

func byteOffsetFromLineCol(s string, targetLine, targetCol int) int {
	lines := strings.Split(s, "\n")
	if targetLine < 0 {
		return 0
	}
	if targetLine >= len(lines) {
		return len(s)
	}
	offset := 0
	for i := 0; i < targetLine; i++ {
		offset += len(lines[i]) + 1
	}
	lineStr := lines[targetLine]
	if targetCol <= 0 {
		return offset
	}
	colCount := 0
	for idx, r := range lineStr {
		if colCount >= targetCol {
			return offset + idx
		}
		colCount++
		_ = r
	}
	return offset + len(lineStr)
}

func (m *Model) layoutComponents() string {
	innerW := maxInt(m.width-4, 16)
	statusH := 1
	headerH := 1
	acH := 0
	if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
		acH = minInt(len(m.acCandidates), 6) + 2
	}

	m.viewport.Width = innerW
	m.input.SetWidth(innerW)
	content := m.renderChatLog()
	// Keep the prompt composer compact at the bottom and give all remaining
	// vertical space to the chat viewport. The input box border consumes 2 rows
	// and one spare row avoids wrapping the layout at the terminal edge.
	const inputH = 3
	vpH := maxInt(m.height-headerH-statusH-acH-(inputH+2)-1, 3)

	m.viewport.Height = vpH
	m.input.SetHeight(inputH)
	return content
}

func (m *Model) refreshViewport(scrollToBottom bool) {
	content := m.layoutComponents()
	m.viewport.SetContent(content)
	if scrollToBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) renderChatLog() string {
	var b strings.Builder
	if len(m.blocks) == 0 {
		b.WriteString(m.renderEmptyState())
	} else {
		for i, blk := range m.blocks {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(m.renderBlock(blk))
		}
	}
	if m.agentRunning && !m.hasRunningBlock() {
		b.WriteByte('\n')
		b.WriteString(m.renderLoadingLine())
	}
	return b.String()
}

func (m *Model) renderEmptyState() string {
	mark := m.styles.EmptyMark.Render("◆") + " " + m.styles.EmptyTitle.Render("Apollo")
	subtitle := m.styles.EmptySubtitle.Render("What are we building today?")
	hints := m.styles.EmptyKey.Render("@ files") +
		m.styles.EmptyHint.Render("   ·   ") +
		m.styles.EmptyKey.Render("/ commands") +
		m.styles.EmptyHint.Render("   ·   ") +
		m.styles.EmptyKey.Render("Ctrl+P models") +
		m.styles.EmptyHint.Render("   ·   ") +
		m.styles.EmptyKey.Render("Shift+Tab mode")
	return "\n" + mark + "\n" + subtitle + "\n\n" + m.styles.EmptyHint.Render("YOUR WORKSPACE  /  READY TO BUILD") + "\n" + m.styles.EmptyHint.Render("Type a message to begin  ·  ") + hints
}

func (m *Model) hasRunningBlock() bool {
	for i := range m.blocks {
		if m.blocks[i].Running {
			return true
		}
	}
	return false
}

func (m *Model) renderLoadingLine() string {
	frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
	secs := 0.0
	if !m.runStartedAt.IsZero() {
		secs = m.now().Sub(m.runStartedAt).Seconds()
		if secs < 0 {
			secs = 0
		}
	}
	return "  " + m.styles.LoadingStyle.Render(fmt.Sprintf(
		"%s Waiting for %s or preparing the next step... (%.1fs) [Esc to cancel]",
		frame,
		m.assistantLabel(),
		secs,
	))
}

func (m *Model) assistantBlockLabel(blk ChatBlock) string {
	label := strings.TrimSpace(blk.Title)
	if label == "" || label == "Apollo" {
		label = m.assistantLabel()
	}
	return label
}

func (m *Model) renderBlock(blk ChatBlock) string {
	switch blk.Kind {
	case BlockUser:
		bar := m.styles.UserBar.Render("▌")
		label := m.styles.UserLabel.Render("You")
		lines := strings.Split(blk.Content, "\n")
		var b strings.Builder
		b.WriteString(bar)
		b.WriteString(" ")
		b.WriteString(label)
		if len(lines) > 0 && lines[0] != "" {
			b.WriteString("  ")
			b.WriteString(m.styles.UserText.Render(lines[0]))
		}
		for _, line := range lines[1:] {
			b.WriteByte('\n')
			b.WriteString(bar)
			b.WriteString("   ")
			if line != "" {
				b.WriteString(m.styles.UserText.Render(line))
			}
		}
		return b.String()

	case BlockAssistant:
		label := m.assistantBlockLabel(blk)
		if strings.TrimSpace(blk.Content) == "" && blk.Running {
			frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
			return "  " + m.styles.LoadingStyle.Render(fmt.Sprintf("%s %s is thinking...", frame, label))
		}
		mark := m.styles.AssistantMark.Render("✦")
		header := mark + " " + m.styles.AssistantLbl.Render(label+":")
		if strings.TrimSpace(blk.Content) == "" {
			return header
		}
		rendered := RenderMarkdown(blk.Content, maxInt(m.viewport.Width-4, 16))
		if rendered == "" {
			rendered = blk.Content
		}
		return header + "\n" + indentBlock(rendered, "  ")

	case BlockThinking:
		secs := blk.Elapsed.Seconds()
		if blk.Running && !blk.StartedAt.IsZero() {
			secs = m.now().Sub(blk.StartedAt).Seconds()
		}
		if secs < 0 {
			secs = 0
		}
		icon := "◇"
		if blk.Expanded {
			icon = "◆"
		}
		if blk.Running {
			hint := "[Alt+O to expand]"
			if blk.Expanded {
				hint = "[Alt+O to collapse]"
			}
			line := fmt.Sprintf("%s Thinking... (%.1fs)  %s", icon, secs, hint)
			if blk.Expanded {
				body := blk.Content
				if body == "" {
					body = "(empty reasoning)"
				}
				line += "\n" + body
			}
			return "  " + m.styles.ThinkingMark.Render(icon) + " " + m.styles.ThinkingStyle.Render(strings.TrimPrefix(line, icon+" "))
		}
		if blk.Expanded {
			body := blk.Content
			if body == "" {
				body = "(empty reasoning)"
			}
			line := fmt.Sprintf("Thinking (%.1fs)  [Alt+O to collapse]\n%s", secs, body)
			return "  " + m.styles.ThinkingMark.Render(icon) + " " + m.styles.ThinkingStyle.Render(line)
		}
		line := fmt.Sprintf("Thinking (%.1fs)  [Alt+O to expand]", secs)
		return "  " + m.styles.ThinkingMark.Render(icon) + " " + m.styles.ThinkingStyle.Render(line)

	case BlockTool:
		summary := strings.TrimSpace(blk.Summary)
		if summary == "" {
			if blk.Running {
				summary = fmt.Sprintf("Running %s...", blk.Title)
			} else if blk.IsError {
				summary = fmt.Sprintf("Failed %s", blk.Title)
			} else {
				summary = fmt.Sprintf("Completed %s", blk.Title)
			}
		}
		style := m.styles.ToolStyle
		markStyle := m.styles.ToolMark
		if blk.IsError {
			style = m.styles.ToolErrStyle
			markStyle = m.styles.ErrorStyle
		}
		if blk.Running {
			frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
			var args struct {
				Command  string `json:"command"`
				Path     string `json:"path"`
				FilePath string `json:"file_path"`
			}
			_ = json.Unmarshal([]byte(blk.Content), &args)
			if blk.Title == "bash" && args.Command != "" {
				command := strings.Join(strings.Fields(args.Command), " ")
				if len([]rune(command)) > 120 {
					command = string([]rune(command)[:120]) + "…"
				}
				summary = "Running command: " + command
			} else if args.Path != "" || args.FilePath != "" {
				path := args.Path
				if path == "" {
					path = args.FilePath
				}
				summary = fmt.Sprintf("Running %s: %s", blk.Title, path)
			}
			return "  " + markStyle.Render(frame) + " " + style.Render(summary)
		}
		if blk.Expanded {
			detail := blk.Diff
			if strings.TrimSpace(detail) == "" {
				detail = blk.Content
			}
			if strings.TrimSpace(detail) == "" {
				detail = "(no details)"
			}
			return "  " + markStyle.Render("▾") + " " + style.Render(summary+":") + "\n" + indentBlock(detail, "    ")
		}
		line := "  " + markStyle.Render("✓") + " " + style.Render(summary+"  [Ctrl+O]")
		if blk.Title == "bash" && strings.TrimSpace(blk.Content) != "" {
			lines := strings.Split(strings.TrimSpace(blk.Content), "\n")
			if len(lines) > 2 {
				lines = append(lines[:2], "…")
			}
			for i, s := range lines {
				if len([]rune(s)) > 160 {
					lines[i] = string([]rune(s)[:160]) + "…"
				}
			}
			line += "\n" + indentBlock(strings.Join(lines, "\n"), "    ")
		}
		return line

	case BlockQueued:
		badge := m.styles.QueuedBadge.Render("[Queued]")
		return badge + " " + m.styles.QueuedBox.Render(blk.Content)

	case BlockError:
		return "  " + m.styles.ErrorStyle.Render("✗ "+blk.Content)

	default:
		return "  " + m.styles.InfoStyle.Render("• "+blk.Content)
	}
}

// renderHeader renders the one-line brand/session title bar.
func (m *Model) renderHeader() string {
	title := strings.TrimSpace(m.sessionTitle)
	if title == "" {
		title = "Untitled session"
	}
	badge := m.styles.BrandBadge.Render("◆ Apollo")
	statusText := "● Ready"
	statusStyle := m.styles.HeaderReady
	if m.agentRunning {
		statusText = "◌ Working"
		active := 0
		for _, block := range m.blocks {
			if block.Kind == BlockTool && block.Running {
				active++
			}
		}
		if active > 0 {
			statusText = fmt.Sprintf("◌ Working · %d tools", active)
		}
		statusStyle = m.styles.HeaderBusy
	}
	status := statusStyle.Render(statusText)
	innerW := maxInt(m.width-2, 8)
	const leftGap = 2
	id := strings.TrimSpace(m.sessionID)

	right := status
	if id != "" {
		metaMax := minInt(34, maxInt(innerW-40, 8))
		metaText := truncateText(id, metaMax)
		withMeta := m.styles.SessionMeta.Render(metaText) + surfaceSpace.Render("  ") + status
		leftTry := lipgloss.Width(badge) + leftGap + 12
		if lipgloss.Width(withMeta)+leftTry <= innerW {
			right = withMeta
		}
	}
	titleMax := innerW - lipgloss.Width(badge) - leftGap - lipgloss.Width(right) - 2
	if titleMax < 4 {
		right = status
		titleMax = maxInt(innerW-lipgloss.Width(badge)-leftGap-lipgloss.Width(right)-2, 4)
	}
	left := badge + surfaceSpace.Render(strings.Repeat(" ", leftGap)) + m.styles.SessionTitle.Render(truncateText(title, titleMax))
	return composeBar(left, right, m.width, m.styles.HeaderBar)
}

func (m *Model) renderStatusBar() string {
	return m.styles.RenderStatusBarWithUsage(
		m.activeModel,
		m.permissionMode,
		m.thinkingLevel,
		m.usedContext,
		m.maxContext,
		m.sessionUsageTotals(),
		m.width,
	)
}

// View renders the full-screen alternate-screen UI.
func (m *Model) View() string {
	if m.quitting {
		return ""
	}

	header := m.renderHeader()
	var body string
	if m.connectForm != nil {
		body = m.renderConnectForm()
	} else if m.pickerKind != PickerNone {
		body = m.renderPickerModal()
	} else {
		var parts []string
		viewportView := lipgloss.NewStyle().Padding(0, 2).Render(m.viewport.View())
		parts = append(parts, viewportView)
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			parts = append(parts, m.renderAutocompleteBox())
		}
		inputStyle := m.styles.InputBox
		if m.agentRunning {
			inputStyle = m.styles.InputBoxBusy
		}
		parts = append(parts, inputStyle.Render(m.input.View()))
		body = lipgloss.JoinVertical(lipgloss.Left, parts...)
	}

	status := m.renderStatusBar()
	return lipgloss.JoinVertical(lipgloss.Left, header, body, status)
}

func (m *Model) renderAutocompleteBox() string {
	maxW := maxInt(m.width-10, 12)
	var lines []string
	for i, c := range m.acCandidates {
		row := fmt.Sprintf("%-24s %s", c.Display, c.Description)
		row = truncateText(row, maxW)
		if i == m.acCursor {
			lines = append(lines, m.styles.AutoSelected.Render(" "+row))
		} else {
			lines = append(lines, " "+row)
		}
	}
	return m.styles.Autocomplete.Render(strings.Join(lines, "\n"))
}

// pickerLayout computes the number of picker rows and optional chrome that fit
// within the current terminal height.
func (m *Model) pickerLayout() (pageSize int, showBlank, showFooter bool) {
	showBlank = m.height >= 10
	showFooter = m.height >= 13
	chrome := 4 + 1 // border (2) + vertical padding (2) + heading
	if m.pickerKind == PickerModel {
		chrome++ // search input line
	}
	if showBlank {
		chrome++
	}
	if showFooter {
		chrome += 2
	}
	pageSize = m.height - 2 - chrome
	if pageSize < 1 {
		pageSize = 1
	}
	return pageSize, showBlank, showFooter
}

func (m *Model) pickerPageSize() int {
	rows, _, _ := m.pickerLayout()
	return rows
}

type pickerDisplayRow struct {
	header    bool
	label     string
	detail    string
	itemIndex int
}

// pickerModelRows interleaves non-selectable provider headings between grouped
// model rows so the picker stays visually structured while the cursor remains
// an index into the selectable item list.
func pickerModelRows(items []PickerItem) []pickerDisplayRow {
	rows := make([]pickerDisplayRow, 0, len(items)+4)
	for i := 0; i < len(items); {
		providerName := strings.TrimSpace(items[i].Provider)
		if providerName == "" {
			providerName = "default"
		}
		j := i + 1
		for j < len(items) && strings.TrimSpace(items[j].Provider) == strings.TrimSpace(items[i].Provider) {
			j++
		}
		rows = append(rows, pickerDisplayRow{
			header: true,
			label:  fmt.Sprintf("▾ %s (%d)", providerName, j-i),
		})
		for k := i; k < j; k++ {
			rows = append(rows, pickerDisplayRow{
				label:     items[k].Label,
				detail:    items[k].Detail,
				itemIndex: k,
			})
		}
		i = j
	}
	return rows
}

func (m *Model) renderModelPickerSearch(width int) string {
	if m.pickerQuery == "" {
		return m.styles.ModalHint.Render(truncateText("Search: type to filter models or providers", width))
	}
	line := truncateText("Search: "+m.pickerQuery+"▏", width)
	return m.styles.PickerRow.Render(line)
}

func (m *Model) renderPickerModal() string {
	total := len(m.pickerItems)
	cursor := m.pickerCursor
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total && total > 0 {
		cursor = total - 1
	}

	pageSize, showBlank, showFooter := m.pickerLayout()
	isModel := m.pickerKind == PickerModel
	start, end := 0, total
	var modelRows []pickerDisplayRow
	modelRowStart, modelRowEnd := 0, 0
	if isModel {
		modelRows = pickerModelRows(m.pickerItems)
		modelRowEnd = len(modelRows)
		cursorRow := 0
		for i, row := range modelRows {
			if !row.header && row.itemIndex == cursor {
				cursorRow = i
				break
			}
		}
		if len(modelRows) > pageSize {
			modelRowStart = cursorRow - pageSize/2
			if modelRowStart < 0 {
				modelRowStart = 0
			}
			if modelRowStart+pageSize > len(modelRows) {
				modelRowStart = len(modelRows) - pageSize
			}
			modelRowEnd = modelRowStart + pageSize
		}
	} else if total > pageSize {
		start = cursor - pageSize/2
		if start < 0 {
			start = 0
		}
		if start+pageSize > total {
			start = total - pageSize
		}
		end = start + pageSize
	}

	danger := m.pickerKind == PickerApproval ||
		m.pickerKind == PickerSessionDelete ||
		m.pickerKind == PickerSessionDeleteAll

	var heading string
	var hint string
	switch m.pickerKind {
	case PickerMode:
		heading = "Select Permission Mode"
		hint = "↑↓ move  ·  Enter apply  ·  Esc cancel"
	case PickerModel:
		if total == 0 {
			heading = "Select Model (0/0)"
		} else {
			heading = fmt.Sprintf("Select Model (%d/%d)", cursor+1, total)
		}
		if m.refreshingModels {
			heading += " · refreshing…"
		}
		if m.pickerQuery != "" {
			hint = "Type to search  ·  ↑↓ move  ·  Enter apply  ·  Ctrl+R refresh  ·  Esc clear"
		} else {
			hint = "Type to search models or providers  ·  ↑↓ move  ·  Enter apply  ·  Ctrl+R refresh  ·  Esc cancel"
		}
	case PickerThinking:
		heading = "Select Thinking Level"
		hint = "↑↓ move  ·  Enter apply  ·  Esc cancel"
	case PickerSessions:
		heading = fmt.Sprintf("Saved Sessions (%d)", total)
		hint = "↑↓ move  ·  Enter load  ·  d delete  ·  D delete all  ·  Esc cancel"
	case PickerSessionDelete:
		heading = "Delete Saved Session?"
		hint = "y / Enter delete  ·  n / Esc cancel"
	case PickerSessionDeleteAll:
		heading = "Delete ALL Saved Sessions?"
		hint = "y / Enter delete all  ·  n / Esc cancel"
	case PickerApproval:
		heading = "Permission Required"
		hint = "↑↓ choose  ·  y approve  ·  n / Esc deny"
	}
	if isModel {
		firstItem, lastItem := -1, -1
		for _, row := range modelRows[modelRowStart:modelRowEnd] {
			if row.header {
				continue
			}
			if firstItem < 0 {
				firstItem = row.itemIndex
			}
			lastItem = row.itemIndex
		}
		if firstItem >= 0 && (firstItem > 0 || lastItem < total-1) {
			heading = fmt.Sprintf("%s  [%d–%d/%d]", heading, firstItem+1, lastItem+1, total)
		}
	} else if start > 0 || end < total {
		if total > 0 {
			heading = fmt.Sprintf("%s  [%d–%d/%d]", heading, start+1, end, total)
		}
	}

	modalW := minInt(maxInt(m.width-4, 24), 76)
	if modalW > m.width {
		modalW = m.width
	}
	innerW := maxInt(modalW-6, 8)
	headingStyle := m.styles.ModalHeading
	boxStyle := m.styles.ModalBox
	if danger {
		headingStyle = lipgloss.NewStyle().Bold(true).Foreground(colError)
		boxStyle = m.styles.ModalDanger
	}

	var b strings.Builder
	b.WriteString(headingStyle.Render(truncateText(heading, innerW)))
	if isModel {
		b.WriteByte('\n')
		b.WriteString(m.renderModelPickerSearch(innerW))
	}
	if showBlank {
		b.WriteString("\n\n")
	} else {
		b.WriteString("\n")
	}
	if isModel {
		if len(modelRows) == 0 {
			empty := "No models available."
			if strings.TrimSpace(m.pickerQuery) != "" {
				empty = fmt.Sprintf("No models match %q.", m.pickerQuery)
			}
			b.WriteString(m.styles.ModalHint.Render(truncateText(empty, innerW)))
		} else {
			for ri := modelRowStart; ri < modelRowEnd; ri++ {
				row := modelRows[ri]
				if row.header {
					b.WriteString(m.styles.PickerGroup.Render(truncateText(row.label, innerW)))
				} else {
					rowCursor := "  "
					if row.itemIndex == cursor {
						rowCursor = "› "
					}
					line := rowCursor + row.label
					if row.detail != "" {
						line += " — " + row.detail
					}
					line = truncateText(line, innerW)
					if row.itemIndex == cursor {
						if pad := innerW - lipgloss.Width(line); pad > 0 {
							line += strings.Repeat(" ", pad)
						}
						b.WriteString(m.styles.PickerSelect.Render(line))
					} else {
						b.WriteString(m.styles.PickerRow.Render(line))
					}
				}
				if ri < modelRowEnd-1 {
					b.WriteByte('\n')
				}
			}
		}
	} else {
		for i := start; i < end; i++ {
			it := m.pickerItems[i]
			rowCursor := "  "
			if i == cursor {
				rowCursor = "› "
			}
			line := rowCursor + it.Label
			if it.Detail != "" {
				line += " — " + it.Detail
			}
			line = truncateText(line, innerW)
			if i == cursor {
				if pad := innerW - lipgloss.Width(line); pad > 0 {
					line += strings.Repeat(" ", pad)
				}
				b.WriteString(m.styles.PickerSelect.Render(line))
			} else {
				b.WriteString(m.styles.PickerRow.Render(line))
			}
			if i < end-1 {
				b.WriteByte('\n')
			}
		}
	}
	if m.pickerKind == PickerApproval && len(m.approvalQueue) > 0 {
		req := m.approvalQueue[0].Request
		// Header (1) + status (1) + modal border/padding (4) consume 6 rows
		// outside the modal content; reserve one blank line between each modal
		// section and two rows for the footer hint.
		contentLimit := maxInt(m.height-6, 1)
		lineCount := 1 // heading
		if showBlank {
			lineCount++
		}
		lineCount += end - start
		previewGap := 0
		if showBlank {
			previewGap = 1
		}
		footerLines := 0
		if showFooter && hint != "" {
			footerLines = 2
		}
		avail := contentLimit - lineCount - footerLines - previewGap
		if avail >= 1 {
			detail := approvalPreviewText(req)
			if detail == "" {
				// Bash approvals carry the command in Summary only; make the
				// full command reviewable instead of just the clipped picker row.
				detail = strings.TrimSpace(req.Summary)
			}
			var previewLines []string
			if detail != "" {
				previewLines = strings.Split(detail, "\n")
			}
			showLines := len(previewLines)
			truncated := showLines > avail
			if truncated {
				// Keep one row for the truncation marker.
				showLines = avail - 1
				if showLines < 0 {
					showLines = 0
				}
			}
			if showLines > 0 || truncated {
				if showBlank {
					b.WriteString("\n\n")
				} else {
					b.WriteByte('\n')
				}
				for i := 0; i < showLines; i++ {
					if i > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(truncateText(strings.TrimRight(previewLines[i], " \t"), innerW))
				}
				if truncated {
					if showLines > 0 {
						b.WriteByte('\n')
					}
					b.WriteString(m.styles.ModalHint.Render(truncateText("… preview truncated", innerW)))
				}
			}
		}
	}
	if showFooter && hint != "" {
		b.WriteString("\n\n")
		b.WriteString(m.styles.ModalHint.Render(truncateText(hint, innerW)))
	}
	modal := boxStyle.Render(b.String())
	return lipgloss.PlaceHorizontal(m.width, lipgloss.Center, modal)
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return strings.TrimSpace(val)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
