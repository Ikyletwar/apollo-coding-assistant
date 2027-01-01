package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/tools"
)

const (
	// DefaultVerifyRepairAttempts is zero: verification failures fail the run
	// unless the operator explicitly opts into bounded model repair attempts.
	DefaultVerifyRepairAttempts = 0
	// MaxVerifyRepairAttempts caps configured repair attempts so a failing
	// verification command can never trap a run in an unbounded loop.
	MaxVerifyRepairAttempts = 5
)

// VerificationCommandResult records the outcome of one verification command.
type VerificationCommandResult struct {
	Command string `json:"command"`
	Passed  bool   `json:"passed"`
	Output  string `json:"output,omitempty"`
}

// VerificationReport is the structured outcome of a verification pass.
type VerificationReport struct {
	Passed   bool                        `json:"passed"`
	Commands []VerificationCommandResult `json:"commands"`
}

// VerificationError is returned by Agent.Run when configured verification
// commands fail after any configured repair attempts are exhausted.
type VerificationError struct {
	Report VerificationReport
}

func (e *VerificationError) Error() string {
	if e == nil {
		return "verification failed"
	}
	var failed []string
	for _, cmd := range e.Report.Commands {
		if !cmd.Passed {
			failed = append(failed, cmd.Command)
		}
	}
	if len(failed) == 0 {
		return "verification failed"
	}
	return "verification failed: " + strings.Join(failed, "; ")
}

// Summary renders the compact command-by-command report used by TUI notices.
func (r VerificationReport) Summary() string {
	var b strings.Builder
	for _, cmd := range r.Commands {
		status := "ok"
		if !cmd.Passed {
			status = "failed"
		}
		fmt.Fprintf(&b, "[%s] %s\n", status, cmd.Command)
		if trimmed := strings.TrimRight(cmd.Output, "\n"); trimmed != "" {
			for _, line := range strings.Split(trimmed, "\n") {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// Text renders the report appended to final assistant output.
func (r VerificationReport) Text() string {
	var b strings.Builder
	b.WriteString("Verification Results:")
	for _, cmd := range r.Commands {
		status := "ok"
		if !cmd.Passed {
			status = "failed"
		}
		fmt.Fprintf(&b, "\n- [%s] %s", status, cmd.Command)
		if trimmed := strings.TrimRight(cmd.Output, "\n"); trimmed != "" {
			for _, line := range strings.Split(trimmed, "\n") {
				fmt.Fprintf(&b, "\n    %s", line)
			}
		}
	}
	return b.String()
}

func cloneVerificationReport(report VerificationReport) VerificationReport {
	out := report
	out.Commands = append([]VerificationCommandResult(nil), report.Commands...)
	return out
}

// LastVerification returns the most recent verification report for this agent,
// if any verification pass has run.
func (a *Agent) LastVerification() (VerificationReport, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastVerification == nil {
		return VerificationReport{}, false
	}
	return cloneVerificationReport(*a.lastVerification), true
}

func (a *Agent) setLastVerification(report VerificationReport) {
	copied := cloneVerificationReport(report)
	a.mu.Lock()
	a.lastVerification = &copied
	a.mu.Unlock()
}

func (a *Agent) clearLastVerification() {
	a.mu.Lock()
	a.lastVerification = nil
	a.mu.Unlock()
}

func (a *Agent) findBashTool() tools.Tool {
	if a.cfg.Registry == nil {
		return nil
	}
	impl, ok := a.cfg.Registry.Get("bash")
	if !ok {
		return nil
	}
	return impl
}

func (a *Agent) verificationTurn() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	turn := a.turnCounter
	if turn <= 0 {
		turn = 1
	}
	return turn
}

// VerifyNow executes explicit ad-hoc verification commands through the
// registered bash tool using the current session permission mode and approval
// handler. It returns a structured command-by-command report.
func (a *Agent) VerifyNow(ctx context.Context, commands []string) (VerificationReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a.findBashTool() == nil {
		return VerificationReport{}, fmt.Errorf("bash tool is not registered")
	}
	report := a.executeVerification(ctx, a.verificationTurn(), commands, false, nil)
	a.setLastVerification(report)
	return report, nil
}

// VerifyConfigured executes operator-configured verification commands without
// interactive approval while retaining timeout, process-group, output-cap, and
// environment-sanitization safeguards.
func (a *Agent) VerifyConfigured(ctx context.Context, commands []string) (VerificationReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a.findBashTool() == nil {
		return VerificationReport{}, fmt.Errorf("bash tool is not registered")
	}
	report := a.executeVerification(ctx, a.verificationTurn(), commands, true, nil)
	a.setLastVerification(report)
	return report, nil
}

func (a *Agent) executeVerification(ctx context.Context, turn int64, commands []string, trusted bool, emit func(Event)) VerificationReport {
	report := VerificationReport{
		Passed:   true,
		Commands: make([]VerificationCommandResult, 0, len(commands)),
	}
	bash := a.findBashTool()
	sess := a.buildSessionContext(turn)
	trustedExec, _ := bash.(tools.TrustedExecutor)
	for _, raw := range commands {
		cmdText := strings.TrimSpace(raw)
		if cmdText == "" {
			continue
		}
		var res tools.ExecResult
		switch {
		case bash == nil:
			res = tools.ExecResult{IsError: true, Output: "verification failed: bash tool is not registered"}
		case ctx.Err() != nil:
			res = tools.ExecResult{IsError: true, Output: ctx.Err().Error()}
		case trusted && trustedExec != nil:
			args, _ := json.Marshal(map[string]string{"command": cmdText})
			out, err := trustedExec.ExecuteTrusted(ctx, sess, args)
			if err != nil {
				out = tools.ExecResult{IsError: true, Output: err.Error()}
			}
			res = out
		default:
			args, _ := json.Marshal(map[string]string{"command": cmdText})
			out, err := bash.Execute(ctx, sess, args)
			if err != nil {
				out = tools.ExecResult{IsError: true, Output: err.Error()}
			}
			res = out
		}
		passed := !res.IsError
		if !passed {
			report.Passed = false
		}
		report.Commands = append(report.Commands, VerificationCommandResult{
			Command: cmdText,
			Passed:  passed,
			Output:  res.Output,
		})
		if emit != nil {
			status := "ok"
			if !passed {
				status = "failed"
			}
			emit(Event{Type: EventVerify, Summary: fmt.Sprintf("%s: %s", status, cmdText), Output: res.Output, IsError: !passed})
		}
	}
	return report
}

func appendVerificationReport(finalText *strings.Builder, report VerificationReport) {
	if finalText == nil || len(report.Commands) == 0 {
		return
	}
	if finalText.Len() > 0 {
		finalText.WriteString("\n\n")
	}
	finalText.WriteString(report.Text())
}

func formatVerificationRepairPrompt(report VerificationReport) string {
	const maxRepairReportTokens = 4000
	reportText := tools.LimitToolOutput(report.Text(), maxRepairReportTokens)
	return "Verification failed. Fix the issues and finish the task again.\n\n" + reportText
}
