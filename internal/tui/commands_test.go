package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/tools"
)

func TestMCPCommandServerListing(t *testing.T) {
	m := &Model{opts: Options{Config: config.Config{MCPServers: map[string]config.MCPServer{"local": {Type: "stdio"}, "remote": {Type: "http", Disabled: true}}}}}
	out, err := cmdMCP(context.Background(), m, "")
	if err != nil || !strings.Contains(out.Notice, "local | stdio | enabled") || !strings.Contains(out.Notice, "remote | http | disabled") {
		t.Fatalf("out=%#v err=%v", out, err)
	}
}
func TestMCPCommandEmpty(t *testing.T) {
	m := &Model{opts: Options{Config: config.Default()}}
	out, err := cmdMCP(context.Background(), m, "list")
	if err != nil || !strings.Contains(out.Notice, "mcp_servers") {
		t.Fatalf("out=%#v err=%v", out, err)
	}
}

func TestApprovalPreviewTextAndBounds(t *testing.T) {
	req := tools.ApprovalRequest{
		Preview: "Edit app.go (+1 -1)",
		Diff:    "--- a/app.go\n+++ b/app.go\n-old\n+new\n",
	}
	text := approvalPreviewText(req)
	if !strings.Contains(text, "Preview: Edit app.go") || !strings.Contains(text, "--- a/app.go") || !strings.Contains(text, "+new") {
		t.Fatalf("approval text missing preview/diff: %q", text)
	}
	if got := approvalPreviewText(tools.ApprovalRequest{}); got != "" {
		t.Fatalf("expected empty detail for empty request, got %q", got)
	}
	huge := approvalPreviewText(tools.ApprovalRequest{Diff: strings.Repeat("x", 10000)})
	if len(huge) > 6100 || !strings.Contains(huge, "approval detail truncated") {
		t.Fatalf("approval text not bounded: len=%d", len(huge))
	}
}

func TestBusyGuardsBlockBlockingCommands(t *testing.T) {
	for _, busy := range []*Model{
		{agentRunning: true},
		{commandRunning: true},
	} {
		if out, _ := cmdUndo(busy, ""); !out.IsError || !strings.Contains(out.Notice, "Cannot undo") {
			t.Fatalf("undo busy guard failed: %+v", out)
		}
		if out, _ := cmdVerify(context.Background(), busy, "true"); !out.IsError || !strings.Contains(out.Notice, "Cannot verify") {
			t.Fatalf("verify busy guard failed: %+v", out)
		}
		if out, _ := cmdInit(context.Background(), busy); !out.IsError || !strings.Contains(out.Notice, "Cannot run /init") {
			t.Fatalf("init busy guard failed: %+v", out)
		}
	}
}

func TestRestoreTurnSnapshotsPrevalidatesTargets(t *testing.T) {
	root := t.TempDir()
	keep := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(keep, []byte("current"), 0644); err != nil {
		t.Fatal(err)
	}
	snaps := []db.Snapshot{
		{Path: "keep.txt", Exists: true, Content: []byte("restored"), Mode: 0644},
		{Path: "../escape.txt", Exists: true, Content: []byte("bad"), Mode: 0644},
	}
	restored, err := restoreTurnSnapshots(root, snaps)
	if err == nil || len(restored) != 0 {
		t.Fatalf("expected prevalidation failure, restored=%v err=%v", restored, err)
	}
	data, err := os.ReadFile(keep)
	if err != nil || string(data) != "current" {
		t.Fatalf("prevalidation failure still mutated earlier target: data=%q err=%v", data, err)
	}

	// Valid restore writes atomically and removes files that did not exist before.
	valid := []db.Snapshot{
		{Path: "keep.txt", Exists: true, Content: []byte("restored"), Mode: 0600},
		{Path: "created.txt", Exists: false, Mode: 0644},
	}
	if err := os.WriteFile(filepath.Join(root, "created.txt"), []byte("temp"), 0644); err != nil {
		t.Fatal(err)
	}
	restored, err = restoreTurnSnapshots(root, valid)
	if err != nil || len(restored) != 2 {
		t.Fatalf("valid restore failed: restored=%v err=%v", restored, err)
	}
	data, _ = os.ReadFile(keep)
	if string(data) != "restored" {
		t.Fatalf("restore content=%q", data)
	}
	info, err := os.Stat(keep)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("restore did not preserve mode 0600: info=%v err=%v", info, err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "created.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("created file was not removed by undo: %v", statErr)
	}

	// A file deleted before undo is recreated with its original content and mode.
	recreate := []db.Snapshot{{Path: "deleted.txt", Exists: true, Content: []byte("back"), Mode: 0640}}
	if restored, err = restoreTurnSnapshots(root, recreate); err != nil || len(restored) != 1 {
		t.Fatalf("recreate restore failed: restored=%v err=%v", restored, err)
	}
	data, err = os.ReadFile(filepath.Join(root, "deleted.txt"))
	if err != nil || string(data) != "back" {
		t.Fatalf("recreated content=%q err=%v", data, err)
	}
	if info, err = os.Stat(filepath.Join(root, "deleted.txt")); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("recreated mode mismatch: info=%v err=%v", info, err)
	}
}

func TestRestoreTurnSnapshotsRollsBackOnSecondFileFailure(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first.txt")
	second := filepath.Join(root, "second.txt")
	if err := os.WriteFile(first, []byte("first-old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second-old"), 0640); err != nil {
		t.Fatal(err)
	}
	snaps := []db.Snapshot{
		{Path: "first.txt", Exists: true, Content: []byte("first-new"), Mode: 0600},
		{Path: "second.txt", Exists: true, Content: []byte("second-new"), Mode: 0600},
	}

	origWrite := restoreWriteFile
	defer func() { restoreWriteFile = origWrite }()
	calls := 0
	restoreWriteFile = func(path string, data []byte, perm os.FileMode) error {
		calls++
		if calls == 2 {
			return errors.New("injected second file failure")
		}
		return tools.AtomicWriteFile(path, data, perm)
	}

	restored, err := restoreTurnSnapshots(root, snaps)
	if err == nil || restored != nil {
		t.Fatalf("expected failure, restored=%v err=%v", restored, err)
	}
	if !strings.Contains(err.Error(), "rolled back 1") {
		t.Fatalf("expected rollback report, got %v", err)
	}
	data, _ := os.ReadFile(first)
	if string(data) != "first-old" {
		t.Fatalf("first file was not rolled back: %q", data)
	}
	if info, _ := os.Stat(first); info == nil || info.Mode().Perm() != 0644 {
		t.Fatalf("first file mode was not rolled back: %v", info)
	}
	data, _ = os.ReadFile(second)
	if string(data) != "second-old" {
		t.Fatalf("second file changed after failed restore: %q", data)
	}
}

func TestRestoreTurnSnapshotsReportsExactPartialStateOnRollbackFailure(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first.txt")
	second := filepath.Join(root, "second.txt")
	if err := os.WriteFile(first, []byte("first-old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second-old"), 0644); err != nil {
		t.Fatal(err)
	}
	snaps := []db.Snapshot{
		{Path: "first.txt", Exists: true, Content: []byte("first-new"), Mode: 0600},
		{Path: "second.txt", Exists: true, Content: []byte("second-new"), Mode: 0600},
	}

	origWrite := restoreWriteFile
	defer func() { restoreWriteFile = origWrite }()
	calls := 0
	restoreWriteFile = func(path string, data []byte, perm os.FileMode) error {
		calls++
		if calls == 2 || calls == 3 {
			return errors.New("injected failure")
		}
		return tools.AtomicWriteFile(path, data, perm)
	}

	restored, err := restoreTurnSnapshots(root, snaps)
	if err == nil || restored != nil {
		t.Fatalf("expected failure, restored=%v err=%v", restored, err)
	}
	if !strings.Contains(err.Error(), "partial restore") || !strings.Contains(err.Error(), "rollback failed for: first.txt") {
		t.Fatalf("missing exact partial report: %v", err)
	}
	data, _ := os.ReadFile(first)
	if string(data) != "first-new" {
		t.Fatalf("expected first file to remain in partial new state, got %q", data)
	}
}

func TestCmdUndoScopeRetainsSnapshotsOnFailureAndLocks(t *testing.T) {
	root := t.TempDir()
	store, err := db.Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("s1", "test"); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "first.txt")
	second := filepath.Join(root, "second.txt")
	if err := os.WriteFile(first, []byte("first-old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second-old"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, snap := range []db.Snapshot{
		{SessionID: "s1", Turn: 1, Path: "first.txt", Exists: true, Mode: 0644, Content: []byte("first-new")},
		{SessionID: "s1", Turn: 1, Path: "second.txt", Exists: true, Mode: 0644, Content: []byte("second-new")},
	} {
		if err := store.SaveSnapshot(snap); err != nil {
			t.Fatal(err)
		}
	}
	m := &Model{opts: Options{Store: store, ProjectRoot: root, Locks: tools.NewFileLockMap()}, sessionID: "s1"}

	origWrite := restoreWriteFile
	defer func() { restoreWriteFile = origWrite }()
	calls := 0
	restoreWriteFile = func(path string, data []byte, perm os.FileMode) error {
		calls++
		if calls == 2 {
			return errors.New("injected failure")
		}
		return tools.AtomicWriteFile(path, data, perm)
	}
	out, err := cmdUndo(m, "")
	if err != nil || !out.IsError {
		t.Fatalf("expected undo failure, out=%+v err=%v", out, err)
	}
	if !strings.Contains(out.Notice, "Snapshots were kept") || !strings.Contains(out.Notice, "not undone") {
		t.Fatalf("failure notice missing retention/scope: %q", out.Notice)
	}
	snaps, err := store.Snapshots("s1", 1)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("snapshots should be retained after failure: len=%d err=%v", len(snaps), err)
	}

	restoreWriteFile = origWrite
	out, err = cmdUndo(m, "")
	if err != nil || out.IsError {
		t.Fatalf("expected retry success, out=%+v err=%v", out, err)
	}
	if !strings.Contains(out.Notice, "Scope:") || !strings.Contains(out.Notice, "Shell/bash changes") {
		t.Fatalf("success notice missing scope limitation: %q", out.Notice)
	}
	snaps, _ = store.Snapshots("s1", 1)
	if len(snaps) != 0 {
		t.Fatalf("snapshots not cleared after success: %d", len(snaps))
	}
}

func TestUndoSerializesWithConcurrentWriteTool(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "shared.txt")
	if err := os.WriteFile(target, []byte("initial"), 0644); err != nil {
		t.Fatal(err)
	}
	boundary, err := tools.NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := tools.NewFileLockMap()
	writeTool := tools.NewWriteFileTool(boundary, locks)
	sess := tools.NewSessionContext("s1", 1, tools.ModeAdmin, nil, nil)

	origWrite := restoreWriteFile
	defer func() { restoreWriteFile = origWrite }()
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	restoreWriteFile = func(path string, data []byte, perm os.FileMode) error {
		once.Do(func() {
			close(started)
			<-release
		})
		return tools.AtomicWriteFile(path, data, perm)
	}

	type restoreResult struct {
		restored []string
		err      error
	}
	restoreDone := make(chan restoreResult, 1)
	go func() {
		restored, err := restoreTurnSnapshots(root, []db.Snapshot{
			{Path: "shared.txt", Exists: true, Content: []byte("undone"), Mode: 0644},
		}, locks)
		restoreDone <- restoreResult{restored: restored, err: err}
	}()
	<-started

	writeDone := make(chan error, 1)
	go func() {
		_, execErr := writeTool.Execute(context.Background(), sess, []byte(`{"path":"shared.txt","content":"from-tool"}`))
		writeDone <- execErr
	}()

	select {
	case err := <-writeDone:
		t.Fatalf("write tool completed while undo held the file lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	res := <-restoreDone
	if res.err != nil || len(res.restored) != 1 {
		t.Fatalf("restore failed: %+v", res)
	}
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("write tool failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write tool did not resume after undo unlocked the file")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "from-tool" {
		t.Fatalf("final content=%q err=%v", data, err)
	}
}
