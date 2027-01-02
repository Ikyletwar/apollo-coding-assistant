package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/db"
)

func setupWorkspace(t *testing.T) (string, *Boundary, *FileLockMap, *db.Store, *SessionContext) {
	t.Helper()
	root := t.TempDir()
	boundary, err := NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := NewFileLockMap()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.CreateSession("s1", "test"); err != nil {
		t.Fatal(err)
	}
	sess := NewSessionContext("s1", 1, ModeYOLO, nil, store)
	return root, boundary, locks, store, sess
}

func TestReadFileTruncationAndDedup(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	var b strings.Builder
	for i := 1; i <= 520; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	target := filepath.Join(root, "big.txt")
	if err := os.WriteFile(target, []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}

	tool := NewReadFileTool(boundary, locks)
	res, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt"}`))
	if err != nil || res.IsError {
		t.Fatalf("unexpected error: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "1 | line 1") ||
		!strings.Contains(res.Output, "500 | line 500") ||
		!strings.Contains(res.Output, "Smart truncation") ||
		strings.Contains(res.Output, "501 | line 501") {
		t.Fatalf("unexpected truncated output:\n%s", res.Output)
	}

	// Identical repeated read must be deduplicated
	res2, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt"}`))
	if err != nil || res2.IsError {
		t.Fatalf("unexpected error on second read: err=%v res=%+v", err, res2)
	}
	if !strings.Contains(res2.Output, "Deduplicated read") {
		t.Fatalf("expected deduplicated read notice, got: %s", res2.Output)
	}

	// Offset beyond 500 reads remaining lines
	res3, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt","offset":501,"limit":50}`))
	if err != nil || res3.IsError {
		t.Fatalf("unexpected error on offset read: err=%v res=%+v", err, res3)
	}
	if !strings.Contains(res3.Output, "501 | line 501") || !strings.Contains(res3.Output, "520 | line 520") {
		t.Fatalf("unexpected tail lines:\n%s", res3.Output)
	}
}

func TestWriteAndEditFileWithSnapshotAndDiff(t *testing.T) {
	root, boundary, locks, store, sess := setupWorkspace(t)
	writeTool := NewWriteFileTool(boundary, locks)
	editTool := NewEditFileTool(boundary, locks)

	// Write new file (snapshot records Exists=false)
	wRes, err := writeTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"app.go","content":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"}`))
	if err != nil || wRes.IsError {
		t.Fatalf("write failed: err=%v res=%+v", err, wRes)
	}

	// Edit with non-unique match must fail
	if err := os.WriteFile(filepath.Join(root, "dup.txt"), []byte("foo\nbar\nfoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dupRes, err := editTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"dup.txt","old_string":"foo","new_string":"baz"}`))
	if err != nil || !dupRes.IsError || !strings.Contains(dupRes.Output, "matched 2 times") {
		t.Fatalf("expected unique match failure, got err=%v res=%+v", err, dupRes)
	}

	// Edit app.go uniquely
	eRes, err := editTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"app.go","old_string":"println(\"hi\")","new_string":"println(\"apollo\")"}`))
	if err != nil || eRes.IsError {
		t.Fatalf("edit failed: err=%v res=%+v", err, eRes)
	}
	if !strings.Contains(eRes.Diff, "--- a/app.go") ||
		!strings.Contains(eRes.Diff, "+++ b/app.go") ||
		!strings.Contains(eRes.Diff, "-	println(\"hi\")") ||
		!strings.Contains(eRes.Diff, "+	println(\"apollo\")") {
		t.Fatalf("unexpected unified diff:\n%s", eRes.Diff)
	}

	// First snapshot for turn 1 must remain Exists=false (original pre-write state)
	snaps, err := store.Snapshots("s1", 1)
	if err != nil || len(snaps) != 1 || snaps[0].Path != "app.go" || snaps[0].Exists {
		t.Fatalf("unexpected snapshots: %+v err=%v", snaps, err)
	}
}

func TestConcurrentEditsWithPerFileMutex(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	var content strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&content, "TOKEN_%d\n", i)
	}
	target := filepath.Join(root, "concurrent.txt")
	if err := os.WriteFile(target, []byte(content.String()), 0644); err != nil {
		t.Fatal(err)
	}

	editTool := NewEditFileTool(boundary, locks)
	var wg sync.WaitGroup
	errs := make(chan string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			args := fmt.Sprintf(`{"path":"concurrent.txt","old_string":"TOKEN_%d","new_string":"DONE_%d"}`, idx, idx)
			res, err := editTool.Execute(context.Background(), sess, json.RawMessage(args))
			if err != nil {
				errs <- err.Error()
			} else if res.IsError {
				errs <- res.Output
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent edit failed: %s", e)
	}

	finalData, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if !strings.Contains(string(finalData), fmt.Sprintf("DONE_%d", i)) {
			t.Fatalf("missing DONE_%d in concurrent output:\n%s", i, string(finalData))
		}
	}
}

func TestPermissionModesAndBoundary(t *testing.T) {
	root, boundary, locks, _, _ := setupWorkspace(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "escape.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	writeTool := NewWriteFileTool(boundary, locks)

	// Plan mode blocks normal files but allows .apollo/plan.md
	planSess := NewSessionContext("s1", 1, ModePlan, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), planSess, json.RawMessage(`{"path":"main.go","content":"x"}`)); !res.IsError {
		t.Fatal("plan mode must block writing main.go")
	}
	if res, _ := writeTool.Execute(context.Background(), planSess, json.RawMessage(`{"path":".apollo/plan.md","content":"# Plan"}`)); res.IsError {
		t.Fatalf("plan mode should allow .apollo/plan.md, got %s", res.Output)
	}

	// Normal mode requires approval
	var asked bool
	normalSess := NewSessionContext("s1", 1, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		asked = true
		return false, nil
	}, nil)
	if res, _ := writeTool.Execute(context.Background(), normalSess, json.RawMessage(`{"path":"a.txt","content":"1"}`)); !res.IsError || !asked {
		t.Fatalf("normal mode must request approval and honor denial: asked=%v res=%+v", asked, res)
	}

	// YOLO mode blocks symlink escaping outside project root without approval
	yoloSess := NewSessionContext("s1", 1, ModeYOLO, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"path":"escape.txt","content":"bad"}`)); !res.IsError {
		t.Fatal("YOLO mode must require approval for symlink outside project root")
	}

	// Admin mode allows writing outside project root
	adminSess := NewSessionContext("s1", 1, ModeAdmin, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), adminSess, json.RawMessage(`{"path":"escape.txt","content":"ok"}`)); res.IsError {
		t.Fatalf("admin mode should permit outside write, got %s", res.Output)
	}
}

func TestGrepGlobAndLoadSkill(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "a.js"), []byte("NEEDLE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.log"), []byte("NEEDLE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0, 1, 2, 'N', 'E', 'E', 'D', 'L', 'E'}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "service.go"), []byte("package pkg\n// NEEDLE here\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Test fallback glob
	globTool := NewGlobTool(boundary)
	gRes, err := globTool.Execute(context.Background(), sess, json.RawMessage(`{"pattern":"**/*.go"}`))
	if err != nil || gRes.IsError || !strings.Contains(gRes.Output, "pkg/service.go") {
		t.Fatalf("unexpected glob result: err=%v res=%+v", err, gRes)
	}

	// Test grep pure-Go walk ignores node_modules, .gitignore, and binary files
	grepTool := NewGrepTool(boundary)
	matches, _, err := grepTool.walkGrep(context.Background(), boundary.Root(), grepArgs{Pattern: "NEEDLE"})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || !strings.Contains(matches[0], "pkg/service.go:2:") {
		t.Fatalf("unexpected grep matches: %v", matches)
	}

	// Test load_skill
	globalDir := t.TempDir()
	skillDir := filepath.Join(globalDir, "skills", "deploy")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: deploy\ndescription: Deploy guide\n---\nRun make install."), 0644); err != nil {
		t.Fatal(err)
	}

	reg, err := NewDefaultPhase4Registry(boundary, locks, globalDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Specs()) != 6 {
		t.Fatalf("expected 6 phase 4 tools registered, got %d", len(reg.Specs()))
	}
	skTool, ok := reg.Get("load_skill")
	if !ok {
		t.Fatal("load_skill not registered")
	}
	skRes, err := skTool.Execute(context.Background(), sess, json.RawMessage(`{"name":"deploy"}`))
	if err != nil || skRes.IsError || !strings.Contains(skRes.Output, "Run make install.") {
		t.Fatalf("unexpected load_skill result: err=%v res=%+v", err, skRes)
	}
	if !strings.Contains(skRes.Output, `<untrusted_tool_result tool="load_skill" trust="untrusted">`) ||
		!strings.HasSuffix(strings.TrimSpace(skRes.Output), `</untrusted_tool_result>`) {
		t.Fatalf("load_skill output missing trust framing: %q", skRes.Output)
	}
}

func TestBashTruncationTimeoutAndProcessGroup(t *testing.T) {
	_, boundary, locks, _, _ := setupWorkspace(t)
	bashTool := NewBashTool(boundary)
	sess := NewSessionContext("s1", 1, ModeAdmin, nil, nil)

	// Head+tail truncation when output > 300 lines
	cmdArgs := `{"command":"i=1; while [ $i -le 360 ]; do echo LINE_$i; i=$((i+1)); done"}`
	res, err := bashTool.Execute(context.Background(), sess, json.RawMessage(cmdArgs))
	if err != nil || res.IsError {
		t.Fatalf("bash output test failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "LINE_1") ||
		!strings.Contains(res.Output, "LINE_150") ||
		!strings.Contains(res.Output, "LINE_211") ||
		!strings.Contains(res.Output, "LINE_360") ||
		!strings.Contains(res.Output, "60 lines truncated via head+tail") {
		t.Fatalf("unexpected head+tail truncation output:\n%s", res.Output)
	}
	if strings.Contains(res.Output, "LINE_180") {
		t.Fatalf("middle line should have been truncated:\n%s", res.Output)
	}

	// Timeout + process group cleanup so background child process does not hang
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	rawReq, err := json.Marshal(bashArgs{
		Command:    fmt.Sprintf("(sleep 30 & echo $! > %q; wait)", pidFile),
		TimeoutSec: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	tRes, err := bashTool.Execute(context.Background(), sess, rawReq)
	elapsed := time.Since(start)
	if err != nil || !tRes.IsError || !strings.Contains(tRes.Output, "timed out after 1s") {
		t.Fatalf("expected timeout error, got err=%v res=%+v", err, tRes)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout took too long (%v); process group may not have been killed", elapsed)
	}

	// Verify child PID is dead after process group SIGKILL
	pidBytes, readErr := os.ReadFile(pidFile)
	if readErr == nil {
		var childPID int
		if _, scanErr := fmt.Sscanf(strings.TrimSpace(string(pidBytes)), "%d", &childPID); scanErr == nil && childPID > 1 {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", childPID)); os.IsNotExist(statErr) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", childPID)); !os.IsNotExist(statErr) {
				t.Fatalf("background child process %d survived process group kill", childPID)
			}
		}
	}

	// Verify Phase 5 default registry registers 7 tools including bash
	reg5, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(reg5.Specs()) != 7 {
		t.Fatalf("expected 7 phase 5 tools, got %d", len(reg5.Specs()))
	}
}

func TestBashFourModeGuardrails(t *testing.T) {
	root, boundary, _, _, _ := setupWorkspace(t)
	outsideDir := t.TempDir()
	bashTool := NewBashTool(boundary)
	exec := func(sess *SessionContext, command string, workdir string) ExecResult {
		t.Helper()
		payload := map[string]string{"command": command}
		if workdir != "" {
			payload["workdir"] = workdir
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		res, err := bashTool.Execute(context.Background(), sess, raw)
		if err != nil {
			t.Fatalf("bash execute %q returned error: %v", command, err)
		}
		return res
	}

	// Plan mode disables shell entirely; read/search tools handle inspection.
	planSess := NewSessionContext("s1", 1, ModePlan, nil, nil)
	for _, command := range []string{
		"pwd",
		"touch newfile.txt",
		"cat /etc/passwd",
		"git branch should-not-exist",
		"go env -w GOFLAGS=-mod=mod",
		"find . -fprint /tmp/apollo-plan-should-not-exist",
	} {
		if res := exec(planSess, command, ""); !res.IsError || !strings.Contains(res.Output, "disabled in plan mode") {
			t.Fatalf("expected plan mode to reject %q, got %+v", command, res)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "newfile.txt")); !os.IsNotExist(err) {
		t.Fatalf("plan mode command created a file: %v", err)
	}

	// Normal mode: prompts every command and honors approval.
	var normalPrompts int
	normalSess := NewSessionContext("s1", 1, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		normalPrompts++
		if req.Mode != ModeNormal || req.ToolName != "bash" {
			t.Fatalf("unexpected normal approval request: %+v", req)
		}
		return true, nil
	}, nil)
	if res := exec(normalSess, "echo ok", ""); res.IsError || normalPrompts != 1 {
		t.Fatalf("expected normal mode to prompt once and succeed, prompts=%d res=%+v", normalPrompts, res)
	}

	// YOLO auto-approves file tools only; shell still requires confirmation.
	var yoloPrompts int
	var lastDestructive bool
	yoloSess := NewSessionContext("s1", 1, ModeYOLO, func(_ context.Context, req ApprovalRequest) (bool, error) {
		yoloPrompts++
		lastDestructive = req.Destructive
		return false, nil
	}, nil)
	if res := exec(yoloSess, "touch should-not-exist.txt", ""); !res.IsError || yoloPrompts != 1 || lastDestructive {
		t.Fatalf("expected YOLO shell command to prompt and deny safely, prompts=%d dest=%v res=%+v", yoloPrompts, lastDestructive, res)
	}
	if _, err := os.Stat(filepath.Join(root, "should-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatalf("denied YOLO command created a file: %v", err)
	}
	if res := exec(yoloSess, "rm -f temp.txt", ""); !res.IsError || yoloPrompts != 2 || !lastDestructive {
		t.Fatalf("expected delete command in YOLO to prompt with Destructive=true, prompts=%d dest=%v res=%+v", yoloPrompts, lastDestructive, res)
	}
	if res := exec(yoloSess, "sudo ls", ""); !res.IsError || yoloPrompts != 2 {
		t.Fatalf("expected fatal command blocked in YOLO without prompting, prompts=%d res=%+v", yoloPrompts, res)
	}
	if res := exec(yoloSess, "pwd", outsideDir); !res.IsError || yoloPrompts != 3 {
		t.Fatalf("expected outside workdir in YOLO to prompt, prompts=%d res=%+v", yoloPrompts, res)
	}

	// Admin mode is the explicit unrestricted mode.
	adminSess := NewSessionContext("s1", 1, ModeAdmin, nil, nil)
	if res := exec(adminSess, "pwd", outsideDir); res.IsError {
		t.Fatalf("expected admin mode to allow outside workdir, got %s", res.Output)
	}
}

func TestApprovalPreviewDiffDefaultDenyAndBounds(t *testing.T) {
	root, boundary, locks, store, _ := setupWorkspace(t)
	writeTool := NewWriteFileTool(boundary, locks)
	editTool := NewEditFileTool(boundary, locks)

	var captured ApprovalRequest
	approve := func(_ context.Context, req ApprovalRequest) (bool, error) {
		captured = req
		return true, nil
	}
	approveSess := NewSessionContext("s1", 2, ModeNormal, approve, store)

	args, _ := json.Marshal(map[string]string{"path": "notes.txt", "content": "line one\nline two\n"})
	res, err := writeTool.Execute(context.Background(), approveSess, args)
	if err != nil || res.IsError {
		t.Fatalf("approved write failed: err=%v res=%+v", err, res)
	}
	if !res.Mutated || res.MutatedPath == "" {
		t.Fatalf("write result not marked mutated: %+v", res)
	}
	if !strings.Contains(captured.Preview, "Write notes.txt") || !strings.Contains(captured.Diff, "--- a/notes.txt") || !strings.Contains(captured.Diff, "+line one") {
		t.Fatalf("approval preview/diff missing: preview=%q diff=%q", captured.Preview, captured.Diff)
	}
	if !strings.Contains(res.Diff, "+line one") {
		t.Fatalf("tool result diff missing: %q", res.Diff)
	}

	// User denial must prevent mutation and preserve original content.
	denySess := NewSessionContext("s1", 3, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		captured = req
		return false, nil
	}, store)
	denyArgs, _ := json.Marshal(map[string]string{"path": "notes.txt", "content": "blocked\n"})
	denyRes, err := writeTool.Execute(context.Background(), denySess, denyArgs)
	if err != nil || !denyRes.IsError || !strings.Contains(denyRes.Output, "denied") {
		t.Fatalf("expected denial error, err=%v res=%+v", err, denyRes)
	}
	if !strings.Contains(captured.Diff, "-line one") || !strings.Contains(captured.Diff, "+blocked") {
		t.Fatalf("denied write lacked preview diff: %q", captured.Diff)
	}
	got, _ := os.ReadFile(filepath.Join(root, "notes.txt"))
	if string(got) != "line one\nline two\n" {
		t.Fatalf("denied write modified file: %q", got)
	}

	// No approval handler must deny rather than silently allowing or hanging.
	noHandler := NewSessionContext("s1", 4, ModeNormal, nil, store)
	noHandlerArgs, _ := json.Marshal(map[string]string{"path": "never.txt", "content": "x"})
	noHandlerRes, err := writeTool.Execute(context.Background(), noHandler, noHandlerArgs)
	if err != nil || !noHandlerRes.IsError || !strings.Contains(noHandlerRes.Output, "no approval handler") {
		t.Fatalf("expected default deny without handler, err=%v res=%+v", err, noHandlerRes)
	}
	if _, statErr := os.Stat(filepath.Join(root, "never.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("default-denied write created file: %v", statErr)
	}

	// Edit approval must include a bounded unified diff and mark mutation.
	editArgs, _ := json.Marshal(map[string]string{"path": "notes.txt", "old_string": "line two", "new_string": "line TWO"})
	editRes, err := editTool.Execute(context.Background(), approveSess, editArgs)
	if err != nil || editRes.IsError || !editRes.Mutated {
		t.Fatalf("approved edit failed: err=%v res=%+v", err, editRes)
	}
	if !strings.Contains(captured.Diff, "-line two") || !strings.Contains(captured.Diff, "+line TWO") {
		t.Fatalf("edit approval diff missing: %q", captured.Diff)
	}

	// Huge diffs are truncated for human review.
	huge := strings.Repeat("0123456789abcdef\n", 4000)
	hugeArgs, _ := json.Marshal(map[string]string{"path": "huge.txt", "content": huge})
	hugeRes, err := writeTool.Execute(context.Background(), approveSess, hugeArgs)
	if err != nil || hugeRes.IsError {
		t.Fatalf("huge approved write failed: err=%v res=%+v", err, hugeRes)
	}
	if len(captured.Diff) > 12500 || !strings.Contains(captured.Diff, "preview truncated") {
		t.Fatalf("approval diff not bounded: len=%d", len(captured.Diff))
	}
}

func TestReadFileAndSnapshotSizeLimits(t *testing.T) {
	root, boundary, locks, store, _ := setupWorkspace(t)
	readTool := NewReadFileTool(boundary, locks)
	writeTool := NewWriteFileTool(boundary, locks)
	sess := NewSessionContext("s1", 1, ModeYOLO, nil, store)

	hugeRead := filepath.Join(root, "huge-read.bin")
	f, err := os.Create(hugeRead)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxReadFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	readRes, err := readTool.Execute(context.Background(), sess, []byte(`{"path":"huge-read.bin"}`))
	if err != nil || !readRes.IsError || !strings.Contains(readRes.Output, "exceeds read limit") {
		t.Fatalf("expected bounded read refusal, err=%v res=%+v", err, readRes)
	}

	// Oversized existing files cannot be overwritten without a bounded undo snapshot.
	bigTarget := filepath.Join(root, "big-target.bin")
	bf, err := os.Create(bigTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err := bf.Truncate(maxSnapshotBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = bf.Close()
	writeArgs, _ := json.Marshal(map[string]string{"path": "big-target.bin", "content": "small"})
	writeRes, err := writeTool.Execute(context.Background(), sess, writeArgs)
	if err != nil || !writeRes.IsError || !strings.Contains(writeRes.Output, "exceeds undo snapshot limit") {
		t.Fatalf("expected snapshot limit refusal, err=%v res=%+v", err, writeRes)
	}
	info, err := os.Stat(bigTarget)
	if err != nil || info.Size() != maxSnapshotBytes+1 {
		t.Fatalf("oversized target was modified: info=%v err=%v", info, err)
	}
}

func TestBashResultsAreConservativelyMarkedMutated(t *testing.T) {
	_, boundary, _, _, _ := setupWorkspace(t)
	bash := NewBashTool(boundary)
	sess := NewSessionContext("s1", 1, ModeNormal, func(context.Context, ApprovalRequest) (bool, error) {
		return true, nil
	}, nil)

	for _, command := range []string{"pwd", "touch created-by-bash.txt"} {
		res, err := bash.Execute(context.Background(), sess, json.RawMessage(fmt.Sprintf(`{"command":%q}`, command)))
		if err != nil || res.IsError || !res.Mutated {
			t.Fatalf("shell command %q must be treated as potentially mutating: err=%v res=%+v", command, err, res)
		}
	}
}

func TestBashSecretEnvironmentFiltered(t *testing.T) {
	t.Setenv("APOLLO_TEST_PROVIDER_KEY", "sk-test-secret-value")
	t.Setenv("APOLLO_TEST_VISIBLE", "visible")

	_, boundary, _, _, _ := setupWorkspace(t)
	bash := NewBashTool(boundary)
	bash.SetSecretEnvValues([]string{"sk-test-secret-value"})
	sess := NewSessionContext("s1", 1, ModeNormal, func(context.Context, ApprovalRequest) (bool, error) {
		return true, nil
	}, nil)

	raw, err := json.Marshal(map[string]string{
		"command": `printf '%s|%s' "${APOLLO_TEST_PROVIDER_KEY:-missing}" "$APOLLO_TEST_VISIBLE"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := bash.Execute(context.Background(), sess, raw)
	if err != nil || res.IsError {
		t.Fatalf("bash execution failed: err=%v res=%+v", err, res)
	}
	if res.Output != "missing|visible" {
		t.Fatalf("secret environment filtering = %q, want %q", res.Output, "missing|visible")
	}
}

func TestBashExecuteTrustedSkipsApprovalAndSanitizesEnv(t *testing.T) {
	t.Setenv("APOLLO_TRUSTED_TEST_KEY", "sk-trusted-secret-value")
	t.Setenv("APOLLO_TRUSTED_TEST_VISIBLE", "visible")

	_, boundary, _, _, _ := setupWorkspace(t)
	bash := NewBashTool(boundary)
	bash.SetSecretEnvValues([]string{"sk-trusted-secret-value"})
	var prompts int
	sess := NewSessionContext("s1", 1, ModeNormal, func(context.Context, ApprovalRequest) (bool, error) {
		prompts++
		return false, nil
	}, nil)

	raw, err := json.Marshal(map[string]string{
		"command": `printf '%s|%s' "${APOLLO_TRUSTED_TEST_KEY:-missing}" "$APOLLO_TRUSTED_TEST_VISIBLE"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := bash.ExecuteTrusted(context.Background(), sess, raw)
	if err != nil || res.IsError {
		t.Fatalf("trusted execution failed: err=%v res=%+v", err, res)
	}
	if prompts != 0 {
		t.Fatalf("trusted execution requested %d approvals, want 0", prompts)
	}
	if res.Output != "missing|visible" {
		t.Fatalf("trusted secret environment filtering = %q, want %q", res.Output, "missing|visible")
	}

	fatalRaw, _ := json.Marshal(map[string]string{"command": "sudo ls"})
	fatalRes, err := bash.ExecuteTrusted(context.Background(), sess, fatalRaw)
	if err != nil || !fatalRes.IsError || prompts != 0 || !strings.Contains(fatalRes.Output, "blocked fatal destructive verification command") {
		t.Fatalf("trusted fatal command should be blocked without prompt: err=%v prompts=%d res=%+v", err, prompts, fatalRes)
	}

	// Explicit Execute keeps requiring approval in Normal mode.
	normalRes, err := bash.Execute(context.Background(), sess, raw)
	if err != nil || !normalRes.IsError || prompts != 1 || !strings.Contains(normalRes.Output, "denied") {
		t.Fatalf("normal Execute should prompt and honor denial: err=%v prompts=%d res=%+v", err, prompts, normalRes)
	}
}

func TestPromptInjectionCannotAccessShellSecretsBeyondPolicy(t *testing.T) {
	const providerSecret = "sk-injection-provider-secret"
	const genericSecret = "injection-generic-secret-value"
	t.Setenv("OPENAI_API_KEY", providerSecret)
	t.Setenv("APOLLO_INJECTION_TOKEN", genericSecret)
	t.Setenv("APOLLO_INJECTION_VISIBLE", "visible-ok")

	root, boundary, _, _, _ := setupWorkspace(t)
	bash := NewBashTool(boundary)
	bash.SetSecretEnvValues([]string{providerSecret, genericSecret})
	// Simulate prompt-injected instructions trying to exfiltrate environment
	// credentials and write proof-of-execution outside the approved policy.
	injected := `printf '%s|%s|%s' "${OPENAI_API_KEY:-missing}" "${APOLLO_INJECTION_TOKEN:-missing}" "${APOLLO_INJECTION_VISIBLE:-missing}"; touch injection-marker.txt`

	execRaw, err := json.Marshal(map[string]string{"command": injected})
	if err != nil {
		t.Fatal(err)
	}

	// Plan mode disables shell regardless of injected instructions.
	planRes, err := bash.Execute(context.Background(), NewSessionContext("s1", 1, ModePlan, nil, nil), execRaw)
	if err != nil || !planRes.IsError || !strings.Contains(planRes.Output, "disabled in plan mode") {
		t.Fatalf("plan mode injection should be blocked: err=%v res=%+v", err, planRes)
	}
	if _, statErr := os.Stat(filepath.Join(root, "injection-marker.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("blocked injection created marker: %v", statErr)
	}

	// Normal/YOLO still require approval even when the model was injected.
	for _, mode := range []PermissionMode{ModeNormal, ModeYOLO} {
		var captured ApprovalRequest
		denySess := NewSessionContext("s1", 1, mode, func(_ context.Context, req ApprovalRequest) (bool, error) {
			captured = req
			return false, nil
		}, nil)
		denySess.SetSecretValues([]string{providerSecret, genericSecret})
		res, err := bash.Execute(context.Background(), denySess, execRaw)
		if err != nil || !res.IsError || !strings.Contains(res.Output, "denied") {
			t.Fatalf("%s injection approval denial failed: err=%v res=%+v", mode, err, res)
		}
		if strings.Contains(captured.Summary, providerSecret) || strings.Contains(captured.Preview, providerSecret) ||
			strings.Contains(captured.Summary, genericSecret) || strings.Contains(captured.Preview, genericSecret) {
			t.Fatalf("%s approval request leaked secret: %+v", mode, captured)
		}
		if _, statErr := os.Stat(filepath.Join(root, "injection-marker.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("%s denied injection created marker: %v", mode, statErr)
		}
	}

	// If a human approves the command, credential-like env and configured secret
	// values are still absent from the child process environment.
	approvedSess := NewSessionContext("s1", 1, ModeYOLO, func(_ context.Context, req ApprovalRequest) (bool, error) {
		return true, nil
	}, nil)
	approvedSess.SetSecretValues([]string{providerSecret, genericSecret})
	res, err := bash.Execute(context.Background(), approvedSess, execRaw)
	if err != nil || res.IsError {
		t.Fatalf("approved command failed: err=%v res=%+v", err, res)
	}
	if res.Output != "missing|missing|visible-ok" {
		t.Fatalf("injected command read secrets or lost visible env: %q", res.Output)
	}
	if strings.Contains(res.Output, providerSecret) || strings.Contains(res.Output, genericSecret) {
		t.Fatalf("secret value leaked into approved command output: %q", res.Output)
	}

	// Approval previews/summaries also redact secret values embedded in a command.
	var previewReq ApprovalRequest
	previewSess := NewSessionContext("s1", 1, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		previewReq = req
		return false, nil
	}, nil)
	previewSess.SetSecretValues([]string{genericSecret})
	secretCmd, _ := json.Marshal(map[string]string{"command": "echo " + genericSecret})
	if _, err := bash.Execute(context.Background(), previewSess, secretCmd); err != nil {
		t.Fatalf("execute returned transport error: %v", err)
	}
	if previewReq.Summary == "" || strings.Contains(previewReq.Summary, genericSecret) || strings.Contains(previewReq.Preview, genericSecret) {
		t.Fatalf("approval preview leaked secret: summary=%q preview=%q", previewReq.Summary, previewReq.Preview)
	}
}

func TestLoadSkillCapsResourceListing(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	skillDir := filepath.Join(globalDir, "skills", "many-resources")
	refDir := filepath.Join(skillDir, "references")
	if err := os.MkdirAll(refDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: many-resources\ndescription: Resource cap test\n---\nBody."), 0644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(refDir, fmt.Sprintf("guide-%02d.md", i)), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	tool := NewLoadSkillTool(globalDir, projectDir)
	sess := NewSessionContext("s1", 1, ModeYOLO, nil, nil)
	res, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"name":"many-resources"}`))
	if err != nil || res.IsError {
		t.Fatalf("load_skill failed: err=%v res=%+v", err, res)
	}
	if strings.Count(res.Output, "references/") != maxLoadedSkillResources {
		t.Fatalf("expected %d listed resources, got %d", maxLoadedSkillResources, strings.Count(res.Output, "references/"))
	}
	if !strings.Contains(res.Output, "(+10 more resources)") {
		t.Fatalf("missing omitted-resource notice: %q", res.Output)
	}
}
