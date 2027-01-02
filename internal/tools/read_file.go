package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	defaultReadLimit = 500
	maxReadLines     = 500
	maxLineChars     = 2000
	maxReadFileBytes = 8 * 1024 * 1024
)

// ReadFileTool reads file contents with line numbers, smart truncation,
// project boundary checks, and session-level deduplication for unchanged reads.
type ReadFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewReadFileTool constructs a ReadFileTool bound to boundary and locks.
func NewReadFileTool(boundary *Boundary, locks *FileLockMap) *ReadFileTool {
	return &ReadFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *ReadFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "read_file",
		Description: "Read a file with 1-based line numbers, optional offset and limit, automatic deduplication of unchanged repeated reads, and smart truncation above 500 lines.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "File path relative to project root or absolute path"},
				"offset": {"type": "integer", "description": "1-based starting line number (default 1)"},
				"limit": {"type": "integer", "description": "Maximum number of lines to return (default 500, max 500)"}
			},
			"required": ["path"]
		}`),
	}
}

type readFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (t *ReadFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in readFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for read_file: %v", err)}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	unlock := t.locks.Lock(canonical)
	defer unlock()

	info, err := os.Stat(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, err)}, nil
	}
	if info.IsDir() {
		return ExecResult{IsError: true, Output: fmt.Sprintf("%s is a directory, not a file", relSlash)}, nil
	}
	if info.Size() > maxReadFileBytes {
		return ExecResult{IsError: true, Output: fmt.Sprintf("refusing to read %s: file size %d exceeds read limit %d bytes; use grep or a shell range command", relSlash, info.Size(), maxReadFileBytes)}, nil
	}

	data, err := os.ReadFile(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("read %s: %v", relSlash, err)}, nil
	}

	offset := in.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := in.Limit
	if limit <= 0 || limit > maxReadLines {
		limit = defaultReadLimit
	}

	digest := sha256.Sum256(data)
	modNano := info.ModTime().UnixNano()
	size := info.Size()
	cacheKey := fmt.Sprintf("%s\x00%d\x00%d", canonical, offset, limit)

	if prev, ok := sess.getReadState(cacheKey); ok &&
		prev.Digest == digest &&
		prev.Size == size &&
		prev.ModTimeNano == modNano {
		endLine := prev.Offset
		if prev.LineCount > 0 {
			endLine = prev.Offset + prev.LineCount - 1
		}
		msg := fmt.Sprintf("[Deduplicated read: %s lines %d-%d (%d total lines) unchanged since earlier read in this session.]",
			relSlash, prev.Offset, endLine, prev.TotalLines)
		return ExecResult{
			Output:  msg,
			Summary: fmt.Sprintf("Deduped %s (L%d)", relSlash, prev.Offset),
		}, nil
	}

	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	var lines []string
	if len(normalized) > 0 {
		lines = strings.Split(string(normalized), "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" && bytes.HasSuffix(normalized, []byte("\n")) {
			lines = lines[:len(lines)-1]
		}
	}

	totalLines := len(lines)
	if totalLines == 0 {
		sess.setReadState(cacheKey, FileReadState{
			ModTimeNano: modNano,
			Size:        size,
			Digest:      digest,
			Offset:      offset,
			Limit:       limit,
			LineCount:   0,
			TotalLines:  0,
		})
		return ExecResult{
			Output:  fmt.Sprintf("%s (empty file, 0 lines)", relSlash),
			Summary: fmt.Sprintf("Read %s (0 lines)", relSlash),
		}, nil
	}

	if offset > totalLines {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("offset %d exceeds total line count (%d) in %s", offset, totalLines, relSlash),
		}, nil
	}

	startIdx := offset - 1
	endIdx := startIdx + limit
	truncated := false
	if endIdx > totalLines {
		endIdx = totalLines
	}
	if endIdx-startIdx > maxReadLines {
		endIdx = startIdx + maxReadLines
		truncated = true
	}
	if endIdx < totalLines {
		truncated = true
	}

	var b strings.Builder
	lineClipped := false
	for i := startIdx; i < endIdx; i++ {
		lineNum := i + 1
		lineText := lines[i]
		if len(lineText) > maxLineChars {
			lineText = truncateUTF8Bytes(lineText, maxLineChars) + "... [line truncated]"
			lineClipped = true
		}
		fmt.Fprintf(&b, "%d | %s\n", lineNum, lineText)
	}

	if truncated {
		nextOffset := endIdx + 1
		remaining := totalLines - endIdx
		fmt.Fprintf(&b, "\n... [Smart truncation: showing lines %d-%d of %d in %s (%d lines remaining). Pass offset=%d to continue reading.]",
			offset, endIdx, totalLines, relSlash, remaining, nextOffset)
	}

	sess.setReadState(cacheKey, FileReadState{
		ModTimeNano: modNano,
		Size:        size,
		Digest:      digest,
		Offset:      offset,
		Limit:       limit,
		LineCount:   endIdx - startIdx,
		TotalLines:  totalLines,
	})

	truncationReason := ""
	if truncated {
		truncationReason = "read_range_limit"
	} else if lineClipped {
		truncationReason = "read_line_limit"
	}
	return ExecResult{
		Output:           strings.TrimRight(b.String(), "\n"),
		Summary:          fmt.Sprintf("Read %s (L%d-%d/%d)", relSlash, offset, endIdx, totalLines),
		TruncationReason: truncationReason,
	}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
