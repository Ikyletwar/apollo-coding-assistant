package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/pmezard/go-difflib/difflib"
)

// EditFileTool performs a surgical exact single-match search-and-replace
// inside an existing file with per-file locking, pre-edit snapshot capture,
// unified diff generation, and atomic temp-file rename writes.
type EditFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewEditFileTool creates an EditFileTool bound to boundary and locks.
func NewEditFileTool(boundary *Boundary, locks *FileLockMap) *EditFileTool {
	return &EditFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *EditFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "edit_file",
		Description: "Surgically replace an exact, unique occurrence of old_string with new_string in an existing file using atomic write and per-turn snapshot rollback.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "Target file path relative to project root or absolute path"},
				"old_string": {"type": "string", "description": "Exact existing text to replace (must match uniquely once)"},
				"new_string": {"type": "string", "description": "Replacement text"}
			},
			"required": ["path", "old_string", "new_string"]
		}`),
	}
}

type editFileArgs struct {
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (t *EditFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in editFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for edit_file: %v", err)}, nil
	}
	if in.OldString == "" {
		return ExecResult{IsError: true, Output: "old_string must not be empty"}, nil
	}
	if in.OldString == in.NewString {
		return ExecResult{IsError: true, Output: "old_string and new_string are identical; no edit needed"}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	preview := fmt.Sprintf("Edit %s: replace %d chars with %d chars", relSlash, len(in.OldString), len(in.NewString))
	diffPreview := ""
	if inside || sess.getMode() == ModeAdmin {
		oldPreview := ""
		if info, statErr := os.Stat(canonical); statErr == nil && !info.IsDir() && info.Size() <= 2*1024*1024 {
			if raw, readErr := os.ReadFile(canonical); readErr == nil {
				oldPreview = string(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")))
			}
		}
		needle := strings.ReplaceAll(in.OldString, "\r\n", "\n")
		replacement := strings.ReplaceAll(in.NewString, "\r\n", "\n")
		if oldPreview != "" && strings.Contains(oldPreview, needle) {
			diffText, added, removed := buildUnifiedDiff(relSlash, oldPreview, strings.Replace(oldPreview, needle, replacement, 1))
			diffPreview = boundApprovalPreview(diffText)
			preview = fmt.Sprintf("Edit %s (+%d -%d)", relSlash, added, removed)
		} else if oldPreview == "" {
			preview = fmt.Sprintf("Edit %s: replace %d chars with %d chars", relSlash, len(needle), len(replacement))
		}
	} else {
		preview = fmt.Sprintf("Edit %s [OUTSIDE PROJECT ROOT]: replace %d chars with %d chars", canonical, len(in.OldString), len(in.NewString))
	}
	if err := t.boundary.AuthorizeWritePreview(ctx, sess, "edit_file", canonical, relSlash, inside, preview, diffPreview); err != nil {
		return ExecResult{IsError: true, Output: err.Error(), ApprovalSource: ResolveApprovalSource(sess, DefaultApprovalSource(sess))}, nil
	}
	approvalSource := ResolveApprovalSource(sess, DefaultApprovalSource(sess))

	unlock := t.locks.Lock(canonical)
	defer unlock()

	info, err := os.Stat(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, err)}, nil
	}
	if info.IsDir() {
		return ExecResult{IsError: true, Output: fmt.Sprintf("cannot edit directory %s", relSlash)}, nil
	}

	rawBytes, err := os.ReadFile(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("read %s: %v", relSlash, err)}, nil
	}

	crlf := bytes.Contains(rawBytes, []byte("\r\n"))
	oldText := string(bytes.ReplaceAll(rawBytes, []byte("\r\n"), []byte("\n")))
	needle := strings.ReplaceAll(in.OldString, "\r\n", "\n")
	replacement := strings.ReplaceAll(in.NewString, "\r\n", "\n")

	matches := strings.Count(oldText, needle)
	if matches == 0 {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("old_string not found in %s", relSlash),
		}, nil
	}
	if matches > 1 {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("old_string matched %d times in %s; provide more surrounding context so it matches uniquely once", matches, relSlash),
		}, nil
	}

	if err := t.boundary.RecordSnapshot(sess, canonical); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("record snapshot for %s: %v", relSlash, err)}, nil
	}

	newText := strings.Replace(oldText, needle, replacement, 1)
	outBytes := []byte(newText)
	if crlf {
		outBytes = bytes.ReplaceAll(outBytes, []byte("\n"), []byte("\r\n"))
	}

	if err := AtomicWriteFile(canonical, outBytes, info.Mode().Perm()); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("write edited %s: %v", relSlash, err)}, nil
	}

	sess.invalidatePath(canonical)

	diffText, added, removed := buildUnifiedDiff(relSlash, oldText, newText)
	summary := fmt.Sprintf("Edited %s (+%d -%d)", relSlash, added, removed)
	output := summary
	if diffText != "" {
		output = summary + "\n\n" + diffText
	}

	return ExecResult{
		Output:         output,
		Summary:        summary,
		Diff:           diffText,
		Mutated:        true,
		MutatedPath:    canonical,
		ApprovalSource: approvalSource,
	}, nil
}

func buildUnifiedDiff(path, oldText, newText string) (string, int, int) {
	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(oldText),
		B:        difflib.SplitLines(newText),
		FromFile: "a/" + path,
		ToFile:   "b/" + path,
		Context:  3,
	}
	rendered, err := difflib.GetUnifiedDiffString(diff)
	if err != nil {
		rendered = ""
	}
	rendered = strings.TrimRight(rendered, "\n")

	var added, removed int
	for _, line := range strings.Split(rendered, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			added++
		} else if strings.HasPrefix(line, "-") {
			removed++
		}
	}

	return rendered, added, removed
}
