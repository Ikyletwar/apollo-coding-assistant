package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	maxGrepMatches = 200
	maxGlobMatches = 300
	maxSearchBytes = 2 * 1024 * 1024
)

var defaultIgnoredNames = map[string]bool{
	".git":         true,
	".apollo":      true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

type gitignoreRule struct {
	negate  bool
	dirOnly bool
	pattern string
}

type ignoreMatcher struct {
	root       string
	rules      []gitignoreRule
	exactNames map[string]bool
}

func newIgnoreMatcher(root string) *ignoreMatcher {
	m := &ignoreMatcher{
		root:       root,
		exactNames: make(map[string]bool),
	}
	for k, v := range defaultIgnoredNames {
		if v {
			m.exactNames[k] = true
		}
	}
	giPath := filepath.Join(root, ".gitignore")
	if data, err := os.ReadFile(giPath); err == nil {
		for _, rawLine := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			negate := false
			if strings.HasPrefix(line, "!") {
				negate = true
				line = strings.TrimSpace(strings.TrimPrefix(line, "!"))
			}
			if line == "" {
				continue
			}
			dirOnly := strings.HasSuffix(line, "/")
			line = strings.TrimPrefix(line, "/")
			line = strings.TrimSuffix(line, "/")
			if line == "" {
				continue
			}
			m.rules = append(m.rules, gitignoreRule{
				negate:  negate,
				dirOnly: dirOnly,
				pattern: line,
			})
		}
	}
	return m
}

func (m *ignoreMatcher) isIgnored(relSlash string, isDir bool) bool {
	if relSlash == "" || relSlash == "." {
		return false
	}
	parts := strings.Split(relSlash, "/")
	for _, part := range parts {
		if m.exactNames[part] {
			return true
		}
	}
	base := parts[len(parts)-1]
	ignored := false
	for _, rule := range m.rules {
		if rule.dirOnly && !isDir {
			continue
		}
		if matchGitignorePattern(rule.pattern, relSlash, base) {
			ignored = !rule.negate
		}
	}
	return ignored
}

func matchGitignorePattern(pattern, relSlash, base string) bool {
	if !strings.Contains(pattern, "/") {
		return matchGlobPattern(pattern, base, base) || matchGlobPattern(pattern, relSlash, base)
	}
	return matchGlobPattern(pattern, relSlash, base)
}

func isBinaryBytes(sample []byte) bool {
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// GrepTool searches file contents using ripgrep (rg) when available, with a
// pure-Go fallback honoring .gitignore and default ignore directories.
type GrepTool struct {
	boundary *Boundary
}

// NewGrepTool creates a GrepTool bound to boundary.
func NewGrepTool(boundary *Boundary) *GrepTool {
	return &GrepTool{boundary: boundary}
}

func (t *GrepTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "grep",
		Description: "Search text or regex patterns across project files (uses ripgrep when available with a Go fallback), respecting .gitignore and default ignore lists.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"pattern": {"type": "string", "description": "Search pattern (regular expression or literal text)"},
				"path": {"type": "string", "description": "Optional subdirectory or file path within the project (default: project root)"},
				"glob": {"type": "string", "description": "Optional file glob filter, e.g. *.go"},
				"case_insensitive": {"type": "boolean", "description": "Case-insensitive matching (default false)"}
			},
			"required": ["pattern"]
		}`),
	}
}

type grepArgs struct {
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	Glob            string `json:"glob"`
	CaseInsensitive bool   `json:"case_insensitive"`
}

func (t *GrepTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in grepArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for grep: %v", err)}, nil
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return ExecResult{IsError: true, Output: "pattern must not be empty"}, nil
	}

	targetArg := in.Path
	if strings.TrimSpace(targetArg) == "" {
		targetArg = "."
	}
	canonical, relSlash, inside, err := t.boundary.Resolve(targetArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if inside && sess.getMode() != ModeAdmin {
		if rgPath, lookErr := exec.LookPath("rg"); lookErr == nil {
			out, truncated, rgErr := t.runRipgrep(ctx, rgPath, canonical, in)
			if rgErr == nil {
				return formatGrepResult(out, truncated, in.Pattern, relSlash), nil
			}
		}
	}

	matches, truncated, walkErr := t.walkGrep(ctx, canonical, in)
	if walkErr != nil {
		return ExecResult{IsError: true, Output: walkErr.Error()}, nil
	}
	return formatGrepResult(matches, truncated, in.Pattern, relSlash), nil
}

func (t *GrepTool) runRipgrep(ctx context.Context, rgPath, searchRoot string, in grepArgs) ([]string, bool, error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmdArgs := []string{
		"--line-number",
		"--no-heading",
		"--color=never",
		"--max-count", "50",
	}
	if in.CaseInsensitive {
		cmdArgs = append(cmdArgs, "-i")
	}
	for ign := range defaultIgnoredNames {
		cmdArgs = append(cmdArgs, "--glob", "!"+ign, "--glob", "!"+ign+"/**")
	}
	if strings.TrimSpace(in.Glob) != "" {
		cmdArgs = append(cmdArgs, "--glob", strings.TrimSpace(in.Glob))
	}
	cmdArgs = append(cmdArgs, "--", in.Pattern, searchRoot)

	cmd := exec.CommandContext(runCtx, rgPath, cmdArgs...)
	// Cap raw ripgrep output before scanning so a broad pattern cannot
	// materialize unbounded memory.
	var stdout cappedBuffer
	stdout.maxBytes = maxSearchBytes * 2
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, false, nil
		}
		return nil, false, err
	}

	var lines []string
	truncated := stdout.notice
	scanner := bufio.NewScanner(strings.NewReader(stdout.String()))
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, searchRoot+string(filepath.Separator)) {
			line = filepath.ToSlash(strings.TrimPrefix(line, searchRoot+string(filepath.Separator)))
		}
		if len(lines) >= maxGrepMatches {
			truncated = true
			break
		}
		lines = append(lines, line)
	}
	return lines, truncated, scanner.Err()
}

func (t *GrepTool) walkGrep(ctx context.Context, searchRoot string, in grepArgs) ([]string, bool, error) {
	expr := in.Pattern
	if in.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, false, fmt.Errorf("invalid regex pattern: %w", err)
	}

	matcher := newIgnoreMatcher(t.boundary.Root())
	globFilter := strings.TrimSpace(in.Glob)
	var matches []string
	truncated := false

	walkErr := filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if truncated {
			return filepath.SkipAll
		}
		if p == searchRoot {
			return nil
		}

		relFromBoundary, err := filepath.Rel(t.boundary.Root(), p)
		relSlash := filepath.ToSlash(relFromBoundary)
		if err != nil || strings.HasPrefix(relSlash, "..") {
			relSlash = filepath.ToSlash(filepath.Base(p))
		}

		if d.IsDir() {
			if matcher.isIgnored(relSlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if matcher.isIgnored(relSlash, false) {
			return nil
		}
		if globFilter != "" {
			if !matchGlobPattern(globFilter, relSlash, d.Name()) {
				return nil
			}
		}

		info, err := d.Info()
		if err != nil || info.Size() > maxSearchBytes {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || isBinaryBytes(data) {
			return nil
		}

		relDisplay := relSlash
		if relTarget, rErr := filepath.Rel(searchRoot, p); rErr == nil && !strings.HasPrefix(filepath.ToSlash(relTarget), "..") {
			relDisplay = filepath.ToSlash(relTarget)
		}

		lines := strings.Split(string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), "\n")
		for idx, line := range lines {
			if re.MatchString(line) {
				if len(matches) >= maxGrepMatches {
					truncated = true
					return filepath.SkipAll
				}
				if len(line) > 500 {
					line = truncateUTF8Bytes(line, 497) + "..."
				}
				matches = append(matches, fmt.Sprintf("%s:%d:%s", relDisplay, idx+1, line))
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, false, walkErr
	}
	sort.Strings(matches)
	return matches, truncated, nil
}

func formatGrepResult(matches []string, truncated bool, pattern, scope string) ExecResult {
	if len(matches) == 0 {
		return ExecResult{
			Output:  fmt.Sprintf("No matches found for %q in %s", pattern, scope),
			Summary: fmt.Sprintf("Grep %q (0 matches)", pattern),
		}
	}
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(m)
		b.WriteByte('\n')
	}
	if truncated {
		fmt.Fprintf(&b, "... [Results capped at %d matches; narrow path or glob to see more.]\n", maxGrepMatches)
	}
	return ExecResult{
		Output:  strings.TrimRight(b.String(), "\n"),
		Summary: fmt.Sprintf("Grep %q (%d matches)", pattern, len(matches)),
	}
}

// GlobTool finds matching files in the project while honoring .gitignore and
// default ignore directories.
type GlobTool struct {
	boundary *Boundary
}

// NewGlobTool creates a GlobTool bound to boundary.
func NewGlobTool(boundary *Boundary) *GlobTool {
	return &GlobTool{boundary: boundary}
}

func (t *GlobTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "glob",
		Description: "Find files matching a glob pattern (e.g. **/*.go or *.md) within the project, respecting .gitignore and default ignore lists.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"pattern": {"type": "string", "description": "Glob pattern such as *.go, internal/**/*.go, or **/*.test.ts"},
				"path": {"type": "string", "description": "Optional starting subdirectory within the project (default: project root)"}
			},
			"required": ["pattern"]
		}`),
	}
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (t *GlobTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in globArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for glob: %v", err)}, nil
	}
	pattern := strings.TrimSpace(in.Pattern)
	if pattern == "" {
		return ExecResult{IsError: true, Output: "pattern must not be empty"}, nil
	}

	startArg := in.Path
	if strings.TrimSpace(startArg) == "" {
		startArg = "."
	}
	canonical, relSlash, inside, err := t.boundary.Resolve(startArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	matcher := newIgnoreMatcher(t.boundary.Root())
	normPat := strings.TrimPrefix(filepath.ToSlash(pattern), "./")

	var found []string
	truncated := false

	walkErr := filepath.WalkDir(canonical, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if truncated {
			return filepath.SkipAll
		}
		if p == canonical {
			return nil
		}

		relBoundary, err := filepath.Rel(t.boundary.Root(), p)
		relBoundarySlash := filepath.ToSlash(relBoundary)
		if err != nil || strings.HasPrefix(relBoundarySlash, "..") {
			relBoundarySlash = filepath.ToSlash(filepath.Base(p))
		}

		if d.IsDir() {
			if matcher.isIgnored(relBoundarySlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if matcher.isIgnored(relBoundarySlash, false) {
			return nil
		}

		relStart, err := filepath.Rel(canonical, p)
		candidate := filepath.ToSlash(relStart)
		if err != nil || strings.HasPrefix(candidate, "..") {
			candidate = relBoundarySlash
		}

		if matchGlobPattern(normPat, candidate, d.Name()) {
			if len(found) >= maxGlobMatches {
				truncated = true
				return filepath.SkipAll
			}
			found = append(found, candidate)
		}
		return nil
	})
	if walkErr != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("glob %s: %v", pattern, walkErr)}, nil
	}

	sort.Strings(found)
	if len(found) == 0 {
		return ExecResult{
			Output:  fmt.Sprintf("No files matched %q in %s", pattern, relSlash),
			Summary: fmt.Sprintf("Glob %q (0 files)", pattern),
		}, nil
	}

	var b strings.Builder
	for _, f := range found {
		b.WriteString(f)
		b.WriteByte('\n')
	}
	if truncated {
		fmt.Fprintf(&b, "... [Results capped at %d files; refine pattern or path.]\n", maxGlobMatches)
	}
	return ExecResult{
		Output:  strings.TrimRight(b.String(), "\n"),
		Summary: fmt.Sprintf("Glob %q (%d files)", pattern, len(found)),
	}, nil
}

func matchGlobPattern(pattern, relPath, baseName string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	relPath = strings.TrimPrefix(filepath.ToSlash(relPath), "./")

	if !strings.Contains(pattern, "/") {
		ok, err := path.Match(pattern, baseName)
		return err == nil && ok
	}

	if strings.Contains(pattern, "**") {
		if strings.HasPrefix(pattern, "**/") {
			suffix := strings.TrimPrefix(pattern, "**/")
			if matchGlobPattern(suffix, relPath, baseName) {
				return true
			}
			parts := strings.Split(relPath, "/")
			for i := 1; i < len(parts); i++ {
				sub := strings.Join(parts[i:], "/")
				if matchGlobPattern(suffix, sub, baseName) {
					return true
				}
			}
			return false
		}

		if idx := strings.Index(pattern, "/**/"); idx >= 0 {
			prefix := pattern[:idx]
			suffix := pattern[idx+4:]
			pathParts := strings.Split(relPath, "/")
			for split := 1; split <= len(pathParts); split++ {
				left := strings.Join(pathParts[:split], "/")
				right := strings.Join(pathParts[split:], "/")
				if right == "" {
					continue
				}
				if matchGlobPattern(prefix, left, pathParts[split-1]) && matchGlobPattern(suffix, right, baseName) {
					return true
				}
			}
			return false
		}
	}

	ok, err := path.Match(pattern, relPath)
	return err == nil && ok
}
