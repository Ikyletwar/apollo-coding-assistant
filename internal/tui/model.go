package tui

import (
	"context"
	"fmt"
	"strings"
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

// SlashActionOutcome allows an external command router (wired in later phases)
// to execute or hand off a slash command while keeping TUI state synchronized.
type SlashActionOutcome struct {
	Handled       bool
	Notice        string
	IsError       bool
	ClearChat     bool
	NewSessionID  string
	NewTitle      string
	NewMode       tools.PermissionMode
	NewProvider   string
	NewModel      string
	NewThinking   provider.ThinkingLevel
	UsedTokens    int
	MaxTokens     int
	OpenPicker    PickerKind
	PickerItems   []PickerItem
	PendingAdmin  bool
	ReplacePins   bool
	Pins          []string
	Quit          bool
	ForwardPrompt string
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

	agentRunning bool
	cancelRun    context.CancelFunc
	runSeq       int
	runStartedAt time.Time
	spinnerFrame int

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

	pickerKind   PickerKind
	pickerItems  []PickerItem
	pickerCursor int
	pendingAdmin bool

	approvalQueue []ApprovalPrompt

	projectFiles []string
	commands     []SlashCommandMeta
	acKind       AutocompleteKind
	acCandidates []AutocompleteCandidate
	acCursor     int
	acStart      int
	acEnd        int

	slashHandler SlashHandler
	eventSender  func(tea.Msg)
	runCtx       context.Context
	nextBlockID  int
	lastCtrlC    time.Time
	now          func() time.Time
	quitting     bool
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
	if maxCtx <= 0 {
		maxCtx = 128000
	}

	ta := textarea.New()
	ta.Placeholder = "Ask Apollo... (@file, /command; Enter send/queue, Shift+Tab mode, Ctrl+P model, Alt+T think, Ctrl+O expand)"
	ta.Prompt = "› "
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
	if len(slashHandler) > 0 {
		handler = slashHandler[0]
	} else {
		handler = NewDefaultSlashHandler()
	}

	m := &Model{
		opts:           opts,
		styles:         DefaultStyles(),
		width:          80,
		height:         24,
		viewport:       vp,
		input:          ta,
		toolBlockByID:  make(map[string]int),
		queuedBlockBy:  make(map[string]int),
		activeProvider: strings.TrimSpace(opts.ActiveProvider),
		activeModel:    strings.TrimSpace(opts.ActiveModel),
		permissionMode: mode,
		thinkingLevel:  think,
		usedContext:    opts.UsedContext,
		maxContext:     maxCtx,
		pins:           append([]string(nil), opts.InitialPins...),
		sessionID:      strings.TrimSpace(opts.SessionID),
		sessionTitle:   strings.TrimSpace(opts.SessionTitle),
		usageByModel:   make(map[string]usageTotals),
		commands:       cmds,
		slashHandler:   handler,
		runCtx:         context.Background(),
		now:            nowFn,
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

// Init starts initial background file scan for @file autocomplete.
func (m *Model) Init() tea.Cmd {
	root := m.opts.ProjectRoot
	return tea.Batch(
		textarea.Blink,
		func() tea.Msg {
			return ProjectFilesLoadedMsg{Files: CollectProjectFiles(root, 300)}
		},
	)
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

// IsRunning reports whether an agent turn is currently executing.
func (m *Model) IsRunning() bool {
	return m.agentRunning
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

// MakeApprovalFunc returns an ApprovalFunc that routes tool permission prompts
// into the TUI's modal approval queue safely.
func (m *Model) MakeApprovalFunc(send func(tea.Msg)) tools.ApprovalFunc {
	return func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
		replyCh := make(chan bool, 1)
		msg := ApprovalRequestMsg{
			Ctx:     ctx,
			Request: req,
			ReplyCh: replyCh,
		}
		if send != nil {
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
		m.openPicker(PickerSessions, sessionPickerItems(ev.Sessions), false)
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

	case ApprovalRequestMsg:
		if ev.Ctx != nil && ev.Ctx.Err() != nil {
			select {
			case ev.ReplyCh <- false:
			default:
			}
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
		m.promoteDrainedQueued()
		m.handleAgentEvent(ev.Event)
		m.refreshViewport(true)
		return m, nil

	case AgentRunDoneMsg:
		m.agentRunning = false
		m.cancelRun = nil
		m.runStartedAt = time.Time{}
		m.finishRunningBlocks()
		m.promoteDrainedQueued()
		m.syncPromptQueueVisuals()
		if ev.Err != nil && ev.Err != context.Canceled {
			m.appendNotice("Agent error: "+ev.Err.Error(), true)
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
	if m.pickerKind == PickerNone {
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
		if m.agentRunning {
			m.cancelActiveRun()
			m.appendNotice("Stopping active stream/tool...", false)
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
		m.openModelPicker()
		return m, nil

	case key.String() == "alt+t" || key.String() == "alt+T":
		m.cycleThinkingLevel()
		m.refreshViewport(false)
		return m, nil

	case key.Type == tea.KeyCtrlO || key.String() == "ctrl+o":
		m.toggleLatestCollapsible()
		m.refreshViewport(true)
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
	m.pendingAdmin = pendingAdmin
}

func (m *Model) closeActivePicker(approved bool) {
	kind := m.pickerKind
	wasAdmin := m.pendingAdmin
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pendingAdmin = false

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

func (m *Model) resolvePendingApprovals(approved bool) {
	for _, ap := range m.approvalQueue {
		select {
		case ap.ReplyCh <- approved:
		default:
		}
	}
	m.approvalQueue = nil
}

func (m *Model) openModelPicker() {
	items := modelPickerItems(m)
	m.openPicker(PickerModel, items, false)
	for i, item := range items {
		if item.Model == m.activeModel &&
			(item.Provider == "" || m.activeProvider == "" || item.Provider == m.activeProvider) {
			m.pickerCursor = i
			break
		}
	}
}

func (m *Model) applyPickerSelection(item PickerItem) {
	kind := m.pickerKind
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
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
	if providerName != "" && providerName != m.activeProvider {
		p, err := provider.BuildFromConfig(m.opts.Config, providerName, nil)
		if err != nil {
			return err
		}
		if m.opts.Agent != nil {
			m.opts.Agent.SetProvider(p)
		}
	}
	m.activeModel = model
	if providerName != "" {
		m.activeProvider = providerName
	}
	if m.opts.Agent != nil {
		m.opts.Agent.SetModel(model)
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
			m.blocks[i].Expanded = !m.blocks[i].Expanded
			return
		}
	}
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
	m.blocks = append(m.blocks, ChatBlock{
		ID:        m.newBlockID("u"),
		Kind:      BlockUser,
		Title:     "You",
		Content:   content,
		StartedAt: m.now(),
	})
}

func (m *Model) executeSlashCommand(raw string) (tea.Model, tea.Cmd) {
	if m.slashHandler != nil {
		out, err := m.slashHandler(m.parentContext(), raw, m)
		if err != nil {
			m.appendNotice("Command error: "+err.Error(), true)
			m.refreshViewport(true)
			return m, nil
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
			}
		}
		m.refreshViewport(true)
		if out.Quit {
			m.quitting = true
			return m, tea.Quit
		}
		return m, nil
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
	case "/model":
		m.openModelPicker()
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
				{ID: "mode-yolo", Label: "YOLO", Detail: "Auto-allow project edits; guard deletes", Mode: tools.ModeYOLO},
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

	case agent.EventCanceled:
		m.finishRunningBlocks()
		m.appendNotice("Operation canceled.", false)

	case agent.EventError:
		m.finishRunningBlocks()
		if ev.Err != nil {
			m.appendNotice("Error: "+ev.Err.Error(), true)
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
	if m.opts.Agent == nil || send == nil || strings.TrimSpace(prompt) == "" || m.agentRunning {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ag := m.opts.Agent
	runCtx, cancel := context.WithCancel(ctx)
	m.cancelRun = cancel
	m.agentRunning = true
	m.runStartedAt = m.now()
	m.spinnerFrame = 0
	// Route tool permission requests through the TUI approval queue.
	ag.SetApprovalFunc(m.MakeApprovalFunc(send))

	m.appendUserBlock(prompt)
	m.refreshViewport(true)

	go func() {
		defer cancel()
		finalText, err := ag.Run(runCtx, prompt, func(ev agent.Event) {
			send(AgentEventMsg{Event: ev})
		})
		send(AgentRunDoneMsg{FinalText: finalText, Err: err})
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
		b.WriteString(m.styles.InfoStyle.Render("Ready. Type a message, @file, or /command."))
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
	return m.styles.LoadingStyle.Render(fmt.Sprintf(
		"%s %s is thinking... (%.1fs) [Esc to cancel]",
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
		return m.styles.UserLabel.Render("You: ") + blk.Content

	case BlockAssistant:
		label := m.assistantBlockLabel(blk)
		if strings.TrimSpace(blk.Content) == "" && blk.Running {
			frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
			return m.styles.LoadingStyle.Render(fmt.Sprintf("%s %s is thinking...", frame, label))
		}
		rendered := RenderMarkdown(blk.Content, m.viewport.Width-2)
		if rendered == "" {
			rendered = blk.Content
		}
		return m.styles.AssistantLbl.Render(label+": ") + rendered

	case BlockThinking:
		secs := blk.Elapsed.Seconds()
		if blk.Running && !blk.StartedAt.IsZero() {
			secs = m.now().Sub(blk.StartedAt).Seconds()
		}
		if secs < 0 {
			secs = 0
		}
		frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
		if blk.Running {
			icon := "▸"
			hint := "[Ctrl+O to expand]"
			if blk.Expanded {
				icon = "▾"
				hint = "[Ctrl+O to collapse]"
			}
			line := fmt.Sprintf("%s %s Thinking... (%.1fs) %s", frame, icon, secs, hint)
			if blk.Expanded {
				body := blk.Content
				if body == "" {
					body = "(empty reasoning)"
				}
				line += "\n" + body
			}
			return m.styles.ThinkingStyle.Render(line)
		}
		if blk.Expanded {
			body := blk.Content
			if body == "" {
				body = "(empty reasoning)"
			}
			return m.styles.ThinkingStyle.Render(fmt.Sprintf("▾ Thinking (%.1fs) [Ctrl+O to collapse]\n%s", secs, body))
		}
		return m.styles.ThinkingStyle.Render(fmt.Sprintf("▸ Thinking (%.1fs) [Ctrl+O to expand]", secs))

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
		if blk.IsError {
			style = m.styles.ToolErrStyle
		}
		if blk.Running {
			return style.Render("▸ " + summary)
		}
		if blk.Expanded {
			detail := blk.Diff
			if strings.TrimSpace(detail) == "" {
				detail = blk.Content
			}
			if strings.TrimSpace(detail) == "" {
				detail = "(no details)"
			}
			return style.Render("▾ " + summary + "\n" + detail)
		}
		return style.Render("✓ " + summary + " [Ctrl+O]")

	case BlockQueued:
		badge := m.styles.QueuedBadge.Render("[Queued]")
		return badge + " " + m.styles.QueuedBox.Render(blk.Content)

	case BlockError:
		return m.styles.ErrorStyle.Render("! " + blk.Content)

	default:
		return m.styles.InfoStyle.Render("• " + blk.Content)
	}
}

// View renders the full-screen alternate-screen UI.
func (m *Model) View() string {
	if m.quitting {
		return ""
	}

	title := "Apollo"
	if m.sessionID != "" {
		title += " • " + m.sessionID
	}
	if m.sessionTitle != "" {
		title += " (" + m.sessionTitle + ")"
	}
	header := m.styles.Header.Render(title)

	var body string
	if m.pickerKind != PickerNone {
		body = m.renderPickerModal()
	} else {
		var parts []string
		parts = append(parts, m.viewport.View())
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			parts = append(parts, m.renderAutocompleteBox())
		}
		parts = append(parts, m.styles.InputBox.Render(m.input.View()))
		body = lipgloss.JoinVertical(lipgloss.Left, parts...)
	}

	statusBase := m.styles.StatusBase.Width(m.width)
	status := statusBase.Render(
		fmt.Sprintf("%s | Mode: %s | Think: %s | %s",
			nonEmptyOr(m.activeModel, "no-model"),
			FormatModeLabel(m.permissionMode),
			FormatThinkLabel(m.thinkingLevel),
			FormatContextPercent(m.usedContext, m.maxContext),
		),
	)
	if m.permissionMode == tools.ModePlan {
		status = statusBase.Render(
			fmt.Sprintf("%s | %s | Think: %s | %s",
				nonEmptyOr(m.activeModel, "no-model"),
				m.styles.ModePlanBadge.Render("Mode: Plan"),
				FormatThinkLabel(m.thinkingLevel),
				FormatContextPercent(m.usedContext, m.maxContext),
			),
		)
	} else if m.permissionMode == tools.ModeAdmin {
		status = statusBase.Render(
			fmt.Sprintf("%s | %s | Think: %s | %s",
				nonEmptyOr(m.activeModel, "no-model"),
				m.styles.ModeAdmnBadge.Render("Mode: Admin [UNRESTRICTED]"),
				FormatThinkLabel(m.thinkingLevel),
				FormatContextPercent(m.usedContext, m.maxContext),
			),
		)
	}

	return lipgloss.JoinVertical(lipgloss.Left, header, body, status)
}

func (m *Model) renderAutocompleteBox() string {
	var lines []string
	for i, c := range m.acCandidates {
		row := fmt.Sprintf("%-26s %s", c.Display, c.Description)
		if i == m.acCursor {
			lines = append(lines, m.styles.AutoSelected.Render(row))
		} else {
			lines = append(lines, row)
		}
	}
	return m.styles.Autocomplete.Render(strings.Join(lines, "\n"))
}

// pickerPageSize returns the number of picker rows that fit in the terminal
// without overflowing the modal. Header, status, modal border/padding, and the
// two-line picker heading account for 8 lines.
func (m *Model) pickerPageSize() int {
	rows := m.height - 8
	if rows < 1 {
		rows = 1
	}
	return rows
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

	pageSize := m.pickerPageSize()
	start, end := 0, total
	if total > pageSize {
		// Center the selected row when possible so adjacent models are visible.
		start = cursor - pageSize/2
		if start < 0 {
			start = 0
		}
		if start+pageSize > total {
			start = total - pageSize
		}
		end = start + pageSize
	}

	var heading string
	switch m.pickerKind {
	case PickerMode:
		heading = "Select Permission Mode (Enter to apply, Esc to cancel)"
	case PickerModel:
		heading = fmt.Sprintf("Select Model (%d/%d) — ↑↓ scroll, Enter apply, Esc cancel", cursor+1, total)
	case PickerThinking:
		heading = fmt.Sprintf("Select Thinking Level for %s — auto-detected (Enter apply, Esc cancel)",
			nonEmptyOr(m.activeModel, "active model"))
	case PickerSessions:
		heading = "Select Saved Session (Enter to load, Esc to cancel)"
	case PickerApproval:
		heading = "Permission Required (y = approve, n/Esc = deny)"
	}
	if start > 0 || end < total {
		if total > 0 {
			heading = fmt.Sprintf("%s  [%d–%d/%d]", heading, start+1, end, total)
		}
	}

	var b strings.Builder
	b.WriteString(m.styles.Header.Render(heading))
	b.WriteString("\n\n")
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
		if i == cursor {
			b.WriteString(m.styles.AutoSelected.Render(line))
		} else {
			b.WriteString(line)
		}
		if i < end-1 {
			b.WriteByte('\n')
		}
	}
	return m.styles.ModalBox.Render(b.String())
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

