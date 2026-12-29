package prompt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildHierarchyAndPins(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(globalDir, "AGENT.md"), []byte("Global rule: always write idiomatic Go."), 0600); err != nil {
		t.Fatal(err)
	}
	// Fallback to CLAUDE.md when AGENT.md is absent
	if err := os.WriteFile(filepath.Join(projectDir, "CLAUDE.md"), []byte("Project rule: zero CGO allowed."), 0644); err != nil {
		t.Fatal(err)
	}

	sp, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
		Skills: []SkillMeta{
			{Name: "go-test", Description: "Run table-driven Go tests"},
		},
		Pins: []string{"Target Linux antiX", "Keep binary under 15MB"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if sp.Instructions.ProjectSource != "CLAUDE.md" {
		t.Fatalf("expected fallback CLAUDE.md, got %q", sp.Instructions.ProjectSource)
	}

	// Highest authority block must appear at the very top before core instructions
	authIdx := strings.Index(sp.Full, "HIGHEST AUTHORITY INSTRUCTIONS")
	coreIdx := strings.Index(sp.Full, "Apollo Coding Agent Harness")
	if authIdx == -1 || coreIdx == -1 || authIdx > coreIdx {
		t.Fatalf("authority block must precede core prompt: authIdx=%d coreIdx=%d", authIdx, coreIdx)
	}

	if !strings.Contains(sp.CacheablePrefix, "Global rule: always write idiomatic Go.") ||
		!strings.Contains(sp.CacheablePrefix, "Project rule: zero CGO allowed.") ||
		!strings.Contains(sp.CacheablePrefix, "- go-test: Run table-driven Go tests") {
		t.Fatalf("missing expected content in cacheable prefix:\n%s", sp.CacheablePrefix)
	}

	// Pins must live in DynamicSuffix so CacheablePrefix stays invariant when pins change
	if strings.Contains(sp.CacheablePrefix, "Target Linux antiX") {
		t.Fatal("pins should not pollute cacheable prefix")
	}
	if !strings.Contains(sp.DynamicSuffix, "1. Target Linux antiX") ||
		!strings.Contains(sp.DynamicSuffix, "2. Keep binary under 15MB") {
		t.Fatalf("missing pins in dynamic suffix:\n%s", sp.DynamicSuffix)
	}

	// AGENT.md takes precedence over CLAUDE.md when present
	if err := os.WriteFile(filepath.Join(projectDir, "AGENT.md"), []byte("Primary AGENT.md rule"), 0644); err != nil {
		t.Fatal(err)
	}
	sp2, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sp2.Instructions.ProjectSource != "AGENT.md" || !strings.Contains(sp2.Full, "Primary AGENT.md rule") {
		t.Fatalf("expected AGENT.md precedence, got %+v", sp2.Instructions)
	}
}

func TestSkillsProgressiveDisclosure(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	globalSkillDir := filepath.Join(globalDir, "skills", "refactor")
	if err := os.MkdirAll(globalSkillDir, 0755); err != nil {
		t.Fatal(err)
	}
	globalSkill := `---
name: refactor
description: Global safe refactoring workflow
---
# Global Refactor Steps
1. Run tests first.`
	if err := os.WriteFile(filepath.Join(globalSkillDir, "SKILL.md"), []byte(globalSkill), 0644); err != nil {
		t.Fatal(err)
	}

	// Project skill overrides global skill with same name
	projSkillDir := filepath.Join(projectDir, ".apollo", "skills", "refactor")
	if err := os.MkdirAll(projSkillDir, 0755); err != nil {
		t.Fatal(err)
	}
	projSkill := `---
name: refactor
description: Project-specific Go refactoring
---
# Project Refactor Steps
1. Run CGO_ENABLED=0 go test ./...`
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte(projSkill), 0644); err != nil {
		t.Fatal(err)
	}

	metas, err := DiscoverSkills(globalDir, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 1 {
		t.Fatalf("expected 1 deduplicated skill, got %d", len(metas))
	}
	if metas[0].Scope != "project" || metas[0].Description != "Project-specific Go refactoring" {
		t.Fatalf("unexpected skill metadata: %+v", metas[0])
	}

	fullSkill, err := LoadSkill(globalDir, projectDir, "refactor")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fullSkill.Body, "CGO_ENABLED=0 go test ./...") {
		t.Fatalf("unexpected full skill body: %q", fullSkill.Body)
	}

	if _, err := LoadSkill(globalDir, projectDir, "nonexistent"); err == nil {
		t.Fatal("expected error for missing skill")
	}
}

type fakeInitCompleter struct {
	calls      int
	lastSystem string
	lastUser   string
	response   string
}

func (f *fakeInitCompleter) CompleteInit(_ context.Context, sys, usr string) (string, error) {
	f.calls++
	f.lastSystem = sys
	f.lastUser = usr
	return f.response, nil
}

func TestScanProjectAndGenerateInit(t *testing.T) {
	root := t.TempDir()

	// Depth 1, 2, 3, and 4 (depth 4 must be pruned)
	deepDir := filepath.Join(root, "a", "b", "c", "d")
	if err := os.MkdirAll(deepDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b", "c", "keep.go"), []byte("package c"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deepDir, "too_deep.go"), []byte("package d"), 0644); err != nil {
		t.Fatal(err)
	}

	// Ignored directories
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("module.exports={}"), 0644); err != nil {
		t.Fatal(err)
	}

	// Manifest file
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module https://example.com\n\ngo 1.24.4\n"), 0644); err != nil {
		t.Fatal(err)
	}

	completer := &fakeInitCompleter{
		response: "```markdown\n# AGENT.md\n\n- Build: go build ./...\n```",
	}

	out, err := GenerateInit(context.Background(), root, completer, true)
	if err != nil {
		t.Fatal(err)
	}
	if completer.calls != 1 {
		t.Fatalf("expected exactly 1 LLM call, got %d", completer.calls)
	}
	if !strings.Contains(completer.lastUser, "a/b/c/keep.go") {
		t.Fatalf("expected depth-3 file in scan:\n%s", completer.lastUser)
	}
	if strings.Contains(completer.lastUser, "too_deep.go") || strings.Contains(completer.lastUser, "node_modules") {
		t.Fatalf("scan leaked ignored or >3 depth paths:\n%s", completer.lastUser)
	}
	if !strings.Contains(completer.lastUser, "module https://example.com") {
		t.Fatalf("expected go.mod content in scan:\n%s", completer.lastUser)
	}

	// Verify outer markdown fence was stripped and AGENT.md written
	if strings.HasPrefix(out, "```") || !strings.Contains(out, "# AGENT.md") {
		t.Fatalf("unexpected generated output: %q", out)
	}
	diskData, err := os.ReadFile(filepath.Join(root, "AGENT.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(diskData) != out {
		t.Fatalf("written file mismatch: got %q want %q", string(diskData), out)
	}
}
