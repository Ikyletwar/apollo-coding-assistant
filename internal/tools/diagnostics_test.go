package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFileReportsTruncationReason(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	for i := 0; i < 600; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(root, "long.txt"), []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}
	boundary, err := NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewReadFileTool(boundary, NewFileLockMap())
	sess := NewSessionContext("s", 1, ModeNormal, nil, nil)
	res, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"long.txt"}`))
	if err != nil || res.IsError {
		t.Fatalf("read failed: res=%+v err=%v", res, err)
	}
	if res.TruncationReason != "read_range_limit" {
		t.Fatalf("truncation reason = %q", res.TruncationReason)
	}
}

func TestLimitToolOutputWithStatus(t *testing.T) {
	short := "small"
	if out, truncated := LimitToolOutputWithStatus(short, 100); out != short || truncated {
		t.Fatalf("short output unexpectedly truncated: %q %v", out, truncated)
	}
	large := strings.Repeat("a", 5000)
	out, truncated := LimitToolOutputWithStatus(large, 100)
	if !truncated || !strings.Contains(out, "truncated") {
		t.Fatalf("large output not truncated: len=%d truncated=%v", len(out), truncated)
	}
}

func TestApprovalSourceForUserAndDeniedWrite(t *testing.T) {
	root := t.TempDir()
	boundary, err := NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewWriteFileTool(boundary, NewFileLockMap())
	args := json.RawMessage(`{"path":"a.txt","content":"hello"}`)

	approve := func(context.Context, ApprovalRequest) (bool, error) { return true, nil }
	sess := NewSessionContext("s", 1, ModeNormal, approve, nil)
	res, err := tool.Execute(context.Background(), sess, args)
	if err != nil || res.IsError {
		t.Fatalf("approved write failed: res=%+v err=%v", res, err)
	}
	if res.ApprovalSource != "user" {
		t.Fatalf("approved approval source = %q", res.ApprovalSource)
	}

	deny := func(context.Context, ApprovalRequest) (bool, error) { return false, nil }
	sessDeny := NewSessionContext("s", 2, ModeNormal, deny, nil)
	res, err = tool.Execute(context.Background(), sessDeny, json.RawMessage(`{"path":"b.txt","content":"no"}`))
	if err != nil || !res.IsError {
		t.Fatalf("denied write should fail as tool result: res=%+v err=%v", res, err)
	}
	if res.ApprovalSource != "denied" {
		t.Fatalf("denied approval source = %q", res.ApprovalSource)
	}
}
