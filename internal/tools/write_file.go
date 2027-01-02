package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/apollo-cli/apollo/internal/provider"
)

// WriteFileTool creates or overwrites a file atomically while recording a
// pre-mutation snapshot for /undo and enforcing permission modes.
type WriteFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewWriteFileTool creates a WriteFileTool bound to boundary and locks.
func NewWriteFileTool(boundary *Boundary, locks *FileLockMap) *WriteFileTool {
	return &WriteFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *WriteFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "write_file",
		Description: "Write full content to a file atomically (temp file + rename), recording a pre-edit snapshot in SQLite for /undo.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "Target file path relative to project root or absolute path"},
				"content": {"type": "string", "description": "Complete content to write to the file"}
			},
			"required": ["path", "content"]
		}`),
	}
}

type writeFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (t *WriteFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in writeFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for write_file: %v", err)}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	preview := fmt.Sprintf("Write %d bytes to %s", len(in.Content), relSlash)
	diffPreview := ""
	if inside || sess.getMode() == ModeAdmin {
		oldText := ""
		if info, statErr := os.Stat(canonical); statErr == nil && !info.IsDir() && info.Size() <= 2*1024*1024 {
			if raw, readErr := os.ReadFile(canonical); readErr == nil {
				oldText = string(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")))
			}
		}
		newText := string(bytes.ReplaceAll([]byte(in.Content), []byte("\r\n"), []byte("\n")))
		diffText, added, removed := buildUnifiedDiff(relSlash, oldText, newText)
		diffPreview = boundApprovalPreview(diffText)
		preview = fmt.Sprintf("Write %s (%d bytes, +%d -%d)", relSlash, len(in.Content), added, removed)
	} else {
		preview = fmt.Sprintf("Write %d bytes to %s [OUTSIDE PROJECT ROOT]", len(in.Content), canonical)
	}
	if err := t.boundary.AuthorizeWritePreview(ctx, sess, "write_file", canonical, relSlash, inside, preview, diffPreview); err != nil {
		return ExecResult{IsError: true, Output: err.Error(), ApprovalSource: ResolveApprovalSource(sess, DefaultApprovalSource(sess))}, nil
	}
	approvalSource := ResolveApprovalSource(sess, DefaultApprovalSource(sess))

	unlock := t.locks.Lock(canonical)
	defer unlock()

	perm := os.FileMode(0644)
	if info, statErr := os.Stat(canonical); statErr == nil {
		if info.IsDir() {
			return ExecResult{IsError: true, Output: fmt.Sprintf("cannot overwrite directory %s with write_file", relSlash)}, nil
		}
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, statErr)}, nil
	}

	if err := t.boundary.RecordSnapshot(sess, canonical); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("record snapshot for %s: %v", relSlash, err)}, nil
	}

	data := []byte(in.Content)
	if err := AtomicWriteFile(canonical, data, perm); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("write_file %s: %v", relSlash, err)}, nil
	}

	sess.invalidatePath(canonical)

	return ExecResult{
		Output:         fmt.Sprintf("Wrote %d bytes to %s", len(data), relSlash),
		Summary:        fmt.Sprintf("Wrote %s (%dB)", relSlash, len(data)),
		Diff:           diffPreview,
		Mutated:        true,
		MutatedPath:    canonical,
		ApprovalSource: approvalSource,
	}, nil
}
