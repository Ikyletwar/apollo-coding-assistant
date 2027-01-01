package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if _, statErr := os.Stat(filepath.Join(root, "created.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("created file was not removed by undo: %v", statErr)
	}
}
