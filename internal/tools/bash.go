package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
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

// BashTool executes shell commands inside a dedicated process group with
// timeout bounds, head+tail output truncation, boundary checks, and 4-mode
// permission enforcement.
type BashTool struct {
	boundary *Boundary
}

// NewBashTool creates a BashTool constrained by boundary.
func NewBashTool(boundary *Boundary) *BashTool {
	return &BashTool{boundary: boundary}
}

func (t *BashTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "bash",
		Description: "Execute a POSIX shell command with process-group cleanup, default 30s timeout (max 120s), head+tail output truncation above 300 lines, and 4-mode permission guardrails.",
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
	var in bashArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for bash: %v", err)}, nil
	}
	cmdStr := strings.TrimSpace(in.Command)
	if cmdStr == "" {
		return ExecResult{IsError: true, Output: "command must not be empty"}, nil
	}

	workdirArg := strings.TrimSpace(in.Workdir)
	if workdirArg == "" {
		workdirArg = "."
	}
	canonicalDir, relDir, inside, err := t.boundary.Resolve(workdirArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if err := t.authorizeCommand(ctx, sess, cmdStr, canonicalDir, relDir, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	timeoutSec := in.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultBashTimeoutSec
	} else if timeoutSec > maxBashTimeoutSec {
		timeoutSec = maxBashTimeoutSec
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = canonicalDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var outBuf cappedBuffer
	outBuf.maxBytes = maxBashRawBytes
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("start bash command: %v", err)}, nil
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

	formatted := formatBashOutput(outBuf.String())
	summary := summarizeCommand(cmdStr, relDir)

	if canceled {
		msg := fmt.Sprintf("Command canceled: %s", cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Canceled " + summary}, nil
	}
	if timedOut {
		msg := fmt.Sprintf("Command timed out after %ds: %s", timeoutSec, cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Timed out " + summary}, nil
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
		return ExecResult{IsError: true, Output: msg, Summary: fmt.Sprintf("Failed (exit %d) %s", exitCode, summary)}, nil
	}

	if formatted == "" {
		formatted = "(no output)"
	}
	return ExecResult{
		Output:  formatted,
		Summary: "Ran " + summary,
		Mutated: !isSafeReadOnlyCommand(cmdStr),
	}, nil
}

func killProcessGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

func (t *BashTool) authorizeCommand(ctx context.Context, sess *SessionContext, cmdStr, canonicalDir, relDir string, inside bool) error {
	mode := sess.getMode()
	if mode == ModeAdmin {
		return nil
	}

	if isFatalDestructiveCommand(cmdStr) {
		return fmt.Errorf("blocked fatal destructive command in %s mode: %s", mode, cmdStr)
	}

	isDelete := isDeleteCommand(cmdStr)

	switch mode {
	case ModePlan:
		if !inside {
			return fmt.Errorf("bash outside project root is blocked in plan mode (%s)", canonicalDir)
		}
		if !isSafeReadOnlyCommand(cmdStr) {
			return fmt.Errorf("command blocked in plan mode (only safe read-only commands allowed): %s", cmdStr)
		}
		return nil

	case ModeYOLO:
		if !inside {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:        mode,
				ToolName:    "bash",
				Path:        canonicalDir,
				Summary:     fmt.Sprintf("Run bash outside project root (%s): %s", canonicalDir, cmdStr),
				Destructive: isDelete,
			})
		}
		if isDelete {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:        mode,
				ToolName:    "bash",
				Path:        canonicalDir,
				Summary:     fmt.Sprintf("Delete files/directories in %s: %s", relDir, cmdStr),
				Destructive: true,
			})
		}
		return nil

	default: // ModeNormal
		outsideNote := ""
		if !inside {
			outsideNote = " [OUTSIDE PROJECT ROOT]"
		}
		return requestApproval(ctx, sess, ApprovalRequest{
			Mode:        ModeNormal,
			ToolName:    "bash",
			Path:        canonicalDir,
			Summary:     fmt.Sprintf("Execute bash in %s%s: %s", canonicalDir, outsideNote, cmdStr),
			Destructive: isDelete,
		})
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
	unsafeFindExec  = regexp.MustCompile(`(^|\s)-exec(dir)?(\s|$)`)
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

var safeReadOnlyPrefixes = []string{
	"git status",
	"git diff",
	"git log",
	"git show",
	"git branch",
	"ls",
	"pwd",
	"cat",
	"head",
	"tail",
	"which",
	"echo",
	"wc",
	"find",
	"grep",
	"rg",
	"go version",
	"go env",
	"go list",
}

func isSafeReadOnlyCommand(cmd string) bool {
	if strings.ContainsAny(cmd, "><`\n\r") || strings.Contains(cmd, "$(") || strings.Contains(cmd, ";") || strings.Contains(cmd, "&&") || strings.Contains(cmd, "||") || strings.Contains(cmd, "|") {
		return false
	}
	trimmed := strings.TrimSpace(cmd)
	if isDeleteCommand(trimmed) || isFatalDestructiveCommand(trimmed) || unsafeFindExec.MatchString(trimmed) {
		return false
	}
	for _, prefix := range safeReadOnlyPrefixes {
		if trimmed == prefix || strings.HasPrefix(trimmed, prefix+" ") || strings.HasPrefix(trimmed, prefix+"\t") {
			return true
		}
	}
	return false
}

func formatBashOutput(raw string) string {
	if raw == "" {
		return ""
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" && strings.HasSuffix(norm, "\n") {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		if len(lines[i]) > maxBashLineChars {
			lines[i] = lines[i][:maxBashLineChars] + "... [line truncated]"
		}
	}

	if len(lines) <= maxBashOutputLines {
		return strings.Join(lines, "\n")
	}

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
	return b.String()
}

func summarizeCommand(cmdStr, relDir string) string {
	shortCmd := strings.Join(strings.Fields(cmdStr), " ")
	if len(shortCmd) > 60 {
		shortCmd = shortCmd[:57] + "..."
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
		} else {
			_, _ = c.buf.Write(p[:remaining])
			if !c.notice {
				c.notice = true
				_, _ = c.buf.WriteString("\n... [raw output byte cap reached]\n")
			}
		}
	} else if !c.notice {
		c.notice = true
		_, _ = c.buf.WriteString("\n... [raw output byte cap reached]\n")
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}
