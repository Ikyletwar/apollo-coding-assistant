package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const defaultShutdownTimeout = 5 * time.Second

// ErrShutdownTimeout reports that active agent or command goroutines did not
// stop within the bounded shutdown grace period.
var ErrShutdownTimeout = errors.New("tui: shutdown timed out waiting for active work")

// Run starts Apollo's full-screen alternate-screen Bubble Tea program for m
// and blocks until the user exits or ctx is canceled.
//
// Asynchronous agent runs launched from the model are bound to ctx and deliver
// their events back into the event loop through program.Send. Extra Bubble Tea
// options are appended after the defaults so callers and tests can override
// input/output behavior.
func Run(ctx context.Context, m *Model, opts ...tea.ProgramOption) error {
	if m == nil {
		return fmt.Errorf("tui: nil model")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	programOpts := make([]tea.ProgramOption, 0, len(opts)+2)
	programOpts = append(programOpts, tea.WithAltScreen(), tea.WithContext(ctx))
	programOpts = append(programOpts, opts...)

	p := tea.NewProgram(m, programOpts...)
	m.SetRunContext(ctx)
	m.SetEventSender(p.Send)

	_, err := p.Run()
	if shutdownErr := m.shutdown(); shutdownErr != nil {
		if err != nil {
			return fmt.Errorf("%w: %v", shutdownErr, err)
		}
		return shutdownErr
	}

	if err == nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// shutdown fences late events, cancels active work, and waits for tracked agent
// and command goroutines to finish before callers close stores or MCP clients.
func (m *Model) shutdown() error {
	lc := m.ensureLifecycle()
	lc.shuttingDown.Store(true)
	m.cancelActiveRun()
	m.resolvePendingApprovals(false)

	timeout := m.shutdownTimeout
	if timeout <= 0 {
		timeout = defaultShutdownTimeout
	}
	done := make(chan struct{})
	go func() {
		lc.activeWG.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return fmt.Errorf("%w after %s; forcing close", ErrShutdownTimeout, timeout)
	}
}
