package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// slashCommandDoneMsg delivers the result of an asynchronous built-in command
// back to the Bubble Tea update loop.
type slashCommandDoneMsg struct {
	Generation uint64
	Name       string
	Outcome    SlashActionOutcome
	Err        error
}

func isAsyncSlashCommand(raw string) bool {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "/verify", "/compact", "/init":
		return true
	default:
		return false
	}
}

// startAsyncSlashCommand runs commands that may call a provider or execute
// tools away from the UI goroutine. Being off the update loop is required for
// approvals to remain interactive and keeps rendering/cancellation responsive.
func (m *Model) startAsyncSlashCommand(raw string) (tea.Model, tea.Cmd) {
	lc := m.ensureLifecycle()
	trimmed := strings.TrimSpace(raw)
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return m, nil
	}
	name := strings.ToLower(fields[0])
	rest := strings.TrimSpace(trimmed[len(fields[0]):])
	if lc.shuttingDown.Load() {
		return m, nil
	}
	if m.agentRunning || m.commandRunning {
		m.appendNotice("Cannot run "+name+" while another operation is in progress. Press Esc first.", true)
		m.refreshViewport(true)
		return m, nil
	}

	var work func(context.Context) (SlashActionOutcome, error)
	switch name {
	case "/verify":
		cmds := verifyCommands(m.opts.Config.VerifyCommands, rest)
		if len(cmds) == 0 {
			m.appendNotice("No verification commands configured. Add \"verify_commands\" to config.json or run /verify <command>.", false)
			m.refreshViewport(true)
			return m, nil
		}
		ag := m.opts.Agent
		trusted := strings.TrimSpace(rest) == ""
		work = func(ctx context.Context) (SlashActionOutcome, error) {
			return verifyOutcome(ctx, ag, cmds, trusted)
		}
	case "/compact":
		ag := m.opts.Agent
		if ag == nil {
			m.appendNotice("No agent is configured for this session.", true)
			m.refreshViewport(true)
			return m, nil
		}
		if len(ag.Messages()) == 0 {
			m.appendNotice("Nothing to compact.", false)
			m.refreshViewport(true)
			return m, nil
		}
		work = func(ctx context.Context) (SlashActionOutcome, error) {
			return compactOutcome(ctx, ag), nil
		}
	case "/init":
		root := strings.TrimSpace(m.opts.ProjectRoot)
		if root == "" {
			wd, err := os.Getwd()
			if err != nil {
				m.appendNotice("Cannot determine project root: "+err.Error(), true)
				m.refreshViewport(true)
				return m, nil
			}
			root = wd
		}
		ag := m.opts.Agent
		cfg := m.opts.Config
		providerName := m.activeProvider
		model := m.activeModel
		thinking := m.thinkingLevel
		work = func(ctx context.Context) (SlashActionOutcome, error) {
			return initOutcome(ctx, root, ag, cfg, providerName, model, thinking)
		}
	default:
		return m, nil
	}

	ctx, cancel := context.WithCancel(m.parentContext())
	m.generation++
	gen := m.generation
	m.activeGeneration = gen
	m.commandRunning = true
	m.commandName = name
	m.commandCancel = cancel
	send := m.eventSender
	if ag := m.opts.Agent; ag != nil {
		ag.SetApprovalFunc(m.makeApprovalFunc(send, gen))
	}
	m.appendNotice(fmt.Sprintf("Running %s...", name), false)
	m.refreshViewport(true)

	lc.activeWG.Add(1)
	go func() {
		defer lc.activeWG.Done()
		defer cancel()
		out, err := work(ctx)
		if lc.shuttingDown.Load() || send == nil {
			return
		}
		send(slashCommandDoneMsg{Generation: gen, Name: name, Outcome: out, Err: err})
	}()
	return m, nil
}

// cancelActiveCommand cancels the currently running async slash command, if any.
func (m *Model) cancelActiveCommand() {
	if m.commandCancel != nil {
		m.commandCancel()
	}
}
