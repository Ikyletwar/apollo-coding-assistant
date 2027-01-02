package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/redact"
)

const (
	defaultBashTimeoutSec = 30
	maxBashTimeoutSec     = 120
	maxBashOutputLines    = 300
	bashHeadLines         = 150
	bashTailLines         = 150
	maxBashLineChars      = 2000
	maxBashRawBytes       = 2 * 1024 * 1024
)

// ShellExecutionPolicy is the single classification shared by bash execution
// and the parallel scheduler's conflict keys. Shell text cannot be safely
// classified as read-only, so every valid shell command is treated as
// potentially mutating and as a global batch barrier.
type ShellExecutionPolicy struct {
	Mutated      bool
	ConflictKeys []string
}

// EvaluateShellExecutionPolicy returns the safety/conflict classification for
// a shell command. Keep this as the only source of truth so execution and
// scheduling cannot disagree about shell side effects.
func EvaluateShellExecutionPolicy(command string) ShellExecutionPolicy {
	_ = command
	return ShellExecutionPolicy{
		Mutated:      true,
		ConflictKeys: []string{"*"},
	}
}

// BashTool executes shell commands inside a dedicated process group with
// timeout bounds, head+tail output truncation, and explicit permission checks.
//
// Shell commands are privileged: Plan mode disables bash, Normal and YOLO modes
// require approval for every command, and only Admin mode runs shell commands
// without confirmation. File tools provide the confined editing path in the
// non-admin modes.
type BashTool struct {
	boundary        *Boundary
	secretEnvValues []string
}

// NewBashTool creates a BashTool constrained by boundary.
func NewBashTool(boundary *Boundary) *BashTool {
	return &BashTool{boundary: boundary}
}

// SetSecretEnvValues configures exact environment values that must not be
// inherited by non-admin shell commands (for example provider API keys expanded
// from the user's environment). Call during tool wiring before execution.
func (t *BashTool) SetSecretEnvValues(values []string) {
	if t == nil {
		return
	}
	t.secretEnvValues = append([]string(nil), values...)
}

func (t *BashTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "bash",
		Description: "Execute a POSIX shell command with process-group cleanup, default 30s timeout (max 120s), and head+tail output truncation above 300 lines. Disabled in plan mode; requires approval in normal and YOLO modes; unrestricted only in admin mode.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"command": {"type": "string", "description": "Shell command to execute"},
				"timeout_sec": {"type": "integer", "description": "Command timeout in seconds (default 30, max 120)"},
				"workdir": {"type": "string", "description": "Working directory relative to project root or absolute path (default: project root)"}
			},
			"required": ["command"]
		}`),
	}
}

type bashArgs struct {
	Command    string `json:"command"`
	TimeoutSec int    `json:"timeout_sec"`
	Workdir    string `json:"workdir"`
}

func (t *BashTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	in, cmdStr, canonicalDir, relDir, inside, invalid := t.parseArgs(args)
	if invalid != nil {
		return *invalid, nil
	}

	if err := t.authorizeCommand(ctx, sess, cmdStr, canonicalDir, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error(), ApprovalSource: ResolveApprovalSource(sess, DefaultApprovalSource(sess))}, nil
	}
	res := t.runBash(ctx, cmdStr, canonicalDir, relDir, in.TimeoutSec, sess.getMode() != ModeAdmin)
	res.ApprovalSource = ResolveApprovalSource(sess, DefaultApprovalSource(sess))
	return res, nil
}

// ExecuteTrusted executes an operator-configured command without interactive
// approval. It is intended for configured verification commands and still
// enforces timeout bounds, process-group cleanup, output capping, fatal command
// blocks, and secret environment filtering.
func (t *BashTool) ExecuteTrusted(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	in, cmdStr, canonicalDir, relDir, _, invalid := t.parseArgs(args)
	if invalid != nil {
		return *invalid, nil
	}
	if sess.getMode() != ModeAdmin && isFatalDestructiveCommand(cmdStr) {
		return ExecResult{IsError: true, Output: fmt.Sprintf("blocked fatal destructive verification command: %s", cmdStr)}, nil
	}
	res := t.runBash(ctx, cmdStr, canonicalDir, relDir, in.TimeoutSec, true)
	res.ApprovalSource = "trusted"
	return res, nil
}

func (t *BashTool) parseArgs(args json.RawMessage) (bashArgs, string, string, string, bool, *ExecResult) {
	var in bashArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return in, "", "", "", false, &ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for bash: %v", err)}
	}
	cmdStr := strings.TrimSpace(in.Command)
	if cmdStr == "" {
		return in, "", "", "", false, &ExecResult{IsError: true, Output: "command must not be empty"}
	}

	workdirArg := strings.TrimSpace(in.Workdir)
	if workdirArg == "" {
		workdirArg = "."
	}
	canonicalDir, relDir, inside, err := t.boundary.Resolve(workdirArg)
	if err != nil {
		return in, "", "", "", false, &ExecResult{IsError: true, Output: err.Error()}
	}
	return in, cmdStr, canonicalDir, relDir, inside, nil
}

func (t *BashTool) runBash(ctx context.Context, cmdStr, canonicalDir, relDir string, timeoutSec int, sanitizeEnv bool) ExecResult {
	if timeoutSec <= 0 {
		timeoutSec = defaultBashTimeoutSec
	} else if timeoutSec > maxBashTimeoutSec {
		timeoutSec = maxBashTimeoutSec
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = canonicalDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if sanitizeEnv {
		cmd.Env = sanitizedEnvironment(t.secretEnvValues)
	}

	var outBuf cappedBuffer
	outBuf.maxBytes = maxBashRawBytes
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("start bash command: %v", err)}
	}

	pgid := cmd.Process.Pid
	go func() {
		done <- cmd.Wait()
	}()

	var runErr error
	timedOut := false
	canceled := false

	select {
	case runErr = <-done:
	case <-runCtx.Done():
		killProcessGroup(pgid)
		runErr = <-done
		if errors.Is(ctx.Err(), context.Canceled) {
			canceled = true
		} else {
			timedOut = true
		}
	}

	formatted, formattedTruncated := formatBashOutput(outBuf.String())
	summary := summarizeCommand(cmdStr, relDir)

	truncationReason := ""
	if formattedTruncated {
		truncationReason = "bash_output_limit"
	}
	if canceled {
		msg := fmt.Sprintf("Command canceled: %s", cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Canceled " + summary, TruncationReason: truncationReason}
	}
	if timedOut {
		msg := fmt.Sprintf("Command timed out after %ds: %s", timeoutSec, cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Timed out " + summary, TruncationReason: truncationReason}
	}
	if runErr != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		msg := fmt.Sprintf("Command failed (exit %d): %s", exitCode, cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		} else {
			msg += "\n" + runErr.Error()
		}
		return ExecResult{IsError: true, Output: msg, Summary: fmt.Sprintf("Failed (exit %d) %s", exitCode, summary), TruncationReason: truncationReason}
	}

	if formatted == "" {
		formatted = "(no output)"
	}
	policy := EvaluateShellExecutionPolicy(cmdStr)
	return ExecResult{
		Output:           formatted,
		Summary:          "Ran " + summary,
		TruncationReason: truncationReason,
		// Shell commands are treated as potentially mutating because command
		// semantics cannot be classified reliably from their text. This keeps
		// post-run verification enabled by default.
		Mutated: policy.Mutated,
	}
}

func killProcessGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

func (t *BashTool) authorizeCommand(ctx context.Context, sess *SessionContext, cmdStr, canonicalDir string, inside bool) error {
	mode := sess.getMode()
	switch mode {
	case ModeAdmin:
		return nil
	case ModePlan:
		// A shell command cannot be confined to a read-only project boundary by
		// textual inspection alone. Plan mode uses the dedicated read/search tools.
		return fmt.Errorf("bash is disabled in plan mode (read-only); use read_file, grep, or glob")
	case ModeNormal, ModeYOLO:
		if isFatalDestructiveCommand(cmdStr) {
			return fmt.Errorf("blocked fatal destructive command in %s mode: %s", mode, cmdStr)
		}
		outsideNote := ""
		if !inside {
			outsideNote = " [OUTSIDE PROJECT ROOT]"
		}
		return requestApproval(ctx, sess, ApprovalRequest{
			Mode:        mode,
			ToolName:    "bash",
			Path:        canonicalDir,
			Summary:     fmt.Sprintf("Execute bash in %s%s: %s", canonicalDir, outsideNote, cmdStr),
			Preview:     fmt.Sprintf("Command: %s\nDirectory: %s", cmdStr, canonicalDir),
			Destructive: isDeleteCommand(cmdStr),
		})
	default:
		return fmt.Errorf("bash blocked in unknown permission mode %q", mode)
	}
}

var (
	fatalRMRootRe   = regexp.MustCompile(`(^|[;&|\s])rm\s+-[a-zA-Z]*r[a-zA-Z]*f?[a-zA-Z]*\s+(/(\*|etc|usr|var|boot|dev|proc|sys|home|root)?(\s|$|;|\|))`)
	fatalMkfsRe     = regexp.MustCompile(`(^|[;&|\s])mkfs(\.[a-z0-9]+)?(\s|$)`)
	fatalDDRe       = regexp.MustCompile(`(^|[;&|\s])dd\s+.*\bof=/dev/`)
	fatalSudoRe     = regexp.MustCompile(`(^|[;&|\s])sudo(\s|$)`)
	sensitiveSSHRe  = regexp.MustCompile(`(~|\$HOME|/root|/home/[^/\s]+)/\.ssh`)
	deleteCmdRe     = regexp.MustCompile(`(^|[;&|\s])(rm|rmdir|unlink|shred)(\s|$)`)
	gitDeleteCmdRe  = regexp.MustCompile(`(^|[;&|\s])git\s+(rm|clean)(\s|$)`)
	findDeleteCmdRe = regexp.MustCompile(`(^|[;&|\s])find(\s+[^\n;|&]*)?\s+-delete(?:\s|$|;|&|\|)`)
)

func isFatalDestructiveCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	return fatalRMRootRe.MatchString(lower) ||
		fatalMkfsRe.MatchString(lower) ||
		fatalDDRe.MatchString(lower) ||
		fatalSudoRe.MatchString(lower) ||
		sensitiveSSHRe.MatchString(cmd)
}

func isDeleteCommand(cmd string) bool {
	return deleteCmdRe.MatchString(cmd) ||
		gitDeleteCmdRe.MatchString(cmd) ||
		findDeleteCmdRe.MatchString(cmd)
}

// sanitizedEnvironment returns the current environment without entries whose
// exact value matches a configured secret or whose name looks credential-like.
// Name-based filtering protects keys injected into the process after startup,
// while value matching avoids breaking commands that rely on unrelated
// environment variables while keeping expanded Apollo credentials out.
func sanitizedEnvironment(secretValues []string) []string {
	env := os.Environ()
	secrets := make(map[string]struct{}, len(secretValues))
	for _, value := range secretValues {
		value = strings.TrimSpace(value)
		if value != "" {
			secrets[value] = struct{}{}
		}
	}
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		key, value, hasValue := strings.Cut(entry, "=")
		if hasValue {
			if _, secret := secrets[value]; secret {
				continue
			}
		}
		if redact.EnvKey(key) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func formatBashOutput(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" && strings.HasSuffix(norm, "\n") {
		lines = lines[:len(lines)-1]
	}
	truncated := outBufTruncated(raw)
	for i := range lines {
		if len(lines[i]) > maxBashLineChars {
			lines[i] = truncateUTF8Bytes(lines[i], maxBashLineChars) + "... [line truncated]"
			truncated = true
		}
	}

	if len(lines) <= maxBashOutputLines {
		return strings.Join(lines, "\n"), truncated
	}
	truncated = true

	omitted := len(lines) - (bashHeadLines + bashTailLines)
	if omitted < 0 {
		omitted = 0
	}

	var b strings.Builder
	for i := 0; i < bashHeadLines && i < len(lines); i++ {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\n... [%d lines truncated via head+tail (showing first %d and last %d of %d lines)] ...\n\n",
		omitted, bashHeadLines, bashTailLines, len(lines))
	tailStart := len(lines) - bashTailLines
	if tailStart < 0 {
		tailStart = 0
	}
	for i := tailStart; i < len(lines); i++ {
		b.WriteString(lines[i])
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String(), truncated
}

func outBufTruncated(raw string) bool {
	return strings.Contains(raw, "[raw output byte cap reached]")
}

func summarizeCommand(cmdStr, relDir string) string {
	shortCmd := strings.Join(strings.Fields(cmdStr), " ")
	if len(shortCmd) > 60 {
		shortCmd = truncateUTF8Bytes(shortCmd, 57) + "..."
	}
	if relDir == "" || relDir == "." {
		return fmt.Sprintf("`%s`", shortCmd)
	}
	return fmt.Sprintf("`%s` in %s", shortCmd, relDir)
}

type cappedBuffer struct {
	buf      bytes.Buffer
	maxBytes int
	notice   bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.maxBytes <= 0 {
		c.maxBytes = maxBashRawBytes
	}
	remaining := c.maxBytes - c.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = c.buf.Write(p)
			return len(p), nil
		}
		combined := append(append([]byte(nil), c.buf.Bytes()...), p...)
		cut := truncateUTF8Bytes(string(combined), c.maxBytes)
		c.buf.Reset()
		_, _ = c.buf.WriteString(cut)
	}
	if !c.notice {
		c.notice = true
		_, _ = c.buf.WriteString("\n... [raw output byte cap reached]\n")
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}
