package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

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
	m.cancelActiveRun()

	if err == nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
