package prompt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMainAgentDelegationAndProgressPolicy(t *testing.T) {
	sp, err := Build(BuildOptions{GlobalConfigDir: t.TempDir(), ProjectRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"unless the user explicitly requests sub-agents", "main Apollo assistant", "Do not delegate these updates to a sub-agent"} {
		if !strings.Contains(sp.Full, rule) {
			t.Errorf("system prompt missing policy %q", rule)
		}
	}
}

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

func TestAGENTSHierarchyAndPrecedence(t *testing.T) {
	globalDir := t.TempDir()
	repo := t.TempDir()
	// Create a git boundary at repo and invoke from a nested subdirectory.
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "pkg", "sub")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "AGENTS.md"), []byte("GLOBAL-AGENTS"), 0600); err != nil {
		t.Fatal(err)
	}
	// Legacy names must lose to AGENTS.md in the same directory.
	if err := os.WriteFile(filepath.Join(globalDir, "AGENT.md"), []byte("GLOBAL-LEGACY"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("ROOT-AGENTS"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("ROOT-CLAUDE-IGNORED"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "AGENT.md"), []byte("PKG-AGENT"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "CRUSH.md"), []byte("SUB-CRUSH"), 0644); err != nil {
		t.Fatal(err)
	}

	inst, err := LoadInstructions(globalDir, sub)
	if err != nil {
		t.Fatal(err)
	}
	if inst.ProjectSource != "AGENTS.md" {
		t.Fatalf("primary project source = %q, want AGENTS.md", inst.ProjectSource)
	}
	var got []string
	for _, f := range inst.ProjectFiles {
		got = append(got, f.Content)
	}
	want := []string{"ROOT-AGENTS", "PKG-AGENT", "SUB-CRUSH"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("nested order = %v, want %v", got, want)
	}
	for _, f := range inst.ProjectFiles {
		if f.Content == "ROOT-CLAUDE-IGNORED" {
			t.Fatal("lower-precedence CLAUDE.md loaded alongside AGENTS.md")
		}
	}

	sp, err := Build(BuildOptions{GlobalConfigDir: globalDir, ProjectRoot: sub})
	if err != nil {
		t.Fatal(err)
	}
	for _, wantText := range []string{"GLOBAL-AGENTS", "ROOT-AGENTS", "PKG-AGENT", "SUB-CRUSH", "(Lower Authority than Harness)"} {
		if !strings.Contains(sp.CacheablePrefix, wantText) {
			t.Fatalf("cacheable prompt missing %q:\n%s", wantText, sp.CacheablePrefix)
		}
	}
	if strings.Contains(sp.CacheablePrefix, "GLOBAL-LEGACY") || strings.Contains(sp.CacheablePrefix, "ROOT-CLAUDE-IGNORED") {
		t.Fatalf("prompt included shadowed instruction files:\n%s", sp.CacheablePrefix)
	}
}

func TestInstructionBudgetTruncation(t *testing.T) {
	globalDir := t.TempDir()
	repo := t.TempDir()
	big := strings.Repeat("0123456789 abcdefghij\n", 2000)
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte(big), 0644); err != nil {
		t.Fatal(err)
	}
	sp, err := Build(BuildOptions{
		GlobalConfigDir:      globalDir,
		ProjectRoot:          repo,
		MaxInstructionTokens: 80,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sp.Truncated || !sp.Instructions.Truncated {
		t.Fatalf("expected truncation flags, sp=%v inst=%v", sp.Truncated, sp.Instructions.Truncated)
	}
	content := sp.Instructions.ProjectFiles[0].Content
	if len(content) > 1000 {
		t.Fatalf("bounded instruction unexpectedly large: %d bytes", len(content))
	}
	if !strings.Contains(content, "truncated to fit instruction token budget") {
		t.Fatalf("expected truncation marker in content: %q", content)
	}
	if len(sp.CacheablePrefix) >= len(big) {
		t.Fatalf("prompt was not bounded: %d >= %d", len(sp.CacheablePrefix), len(big))
	}
}

func TestSkillsIndexMalformedTraversalAndResources(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	// Standard skill with resources and nested metadata.
	skillDir := filepath.Join(projectDir, ".apollo", "skills", "review")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0755); err != nil {
		t.Fatal(err)
	}
	skillBody := `---
name: review
description: >
  Review code changes carefully
  before merge
license: MIT
allowed-tools: [read_file, grep]
metadata:
  owner: platform
---
# Review Body
SECRET_BODY_TOKEN
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillBody), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "references", "checklist.md"), []byte(strings.Repeat("check\n", 100)), 0644); err != nil {
		t.Fatal(err)
	}

	// Malformed skill must not abort discovery.
	badDir := filepath.Join(projectDir, ".apollo", "skills", "broken")
	if err := os.MkdirAll(badDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "SKILL.md"), []byte("---\nname: broken\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Symlink skill directory escaping project skills root must be skipped.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("---\nname: escape\ndescription: evil\n---\nEVIL"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(projectDir, ".apollo", "skills", "escape")); err != nil {
		t.Fatal(err)
	}

	// SKILLS.md index may point to a custom in-scope relative path.
	customDir := filepath.Join(projectDir, ".apollo", "custom", "lint")
	if err := os.MkdirAll(customDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "SKILL.md"), []byte("---\nname: lint\ndescription: Custom lint skill\n---\nLINT_BODY"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "SKILLS.md"), []byte("# Skills\n- [lint](.apollo/custom/lint/SKILL.md)\n- [missing](does-not-exist)\n- [escape-index](../../outside/SKILL.md)\n"), 0644); err != nil {
		t.Fatal(err)
	}

	report, err := DiscoverSkillsReport(globalDir, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]SkillMeta{}
	for _, sk := range report.Skills {
		names[sk.Name] = sk
	}
	if _, ok := names["review"]; !ok {
		t.Fatalf("review skill missing: %+v", report)
	}
	if _, ok := names["lint"]; !ok {
		t.Fatalf("indexed lint skill missing: %+v", report)
	}
	if _, ok := names["broken"]; ok {
		t.Fatal("malformed skill was not skipped")
	}
	if _, ok := names["escape"]; ok {
		t.Fatal("symlink-escaping skill was not skipped")
	}
	if _, ok := names["escape-index"]; ok {
		t.Fatal("index traversal skill was not skipped")
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected warnings for malformed/symlink/index issues")
	}
	rev := names["review"]
	if rev.Description != "Review code changes carefully before merge" {
		t.Fatalf("folded description = %q", rev.Description)
	}
	if rev.License != "MIT" || len(rev.AllowedTools) != 2 || rev.Metadata["owner"] != "platform" {
		t.Fatalf("frontmatter metadata not parsed: %+v", rev)
	}
	foundResource := false
	for _, r := range rev.Resources {
		if r.Path == "references/checklist.md" {
			foundResource = true
		}
	}
	if !foundResource {
		t.Fatalf("resources = %+v", rev.Resources)
	}

	// Progressive disclosure: Build includes metadata only, never the body.
	sp, err := Build(BuildOptions{GlobalConfigDir: globalDir, ProjectRoot: projectDir, Skills: report.Skills})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sp.CacheablePrefix, "- review: Review code changes carefully before merge") {
		t.Fatalf("skill index missing description:\n%s", sp.CacheablePrefix)
	}
	if strings.Contains(sp.CacheablePrefix, "SECRET_BODY_TOKEN") {
		t.Fatalf("skill body leaked into prompt index:\n%s", sp.CacheablePrefix)
	}
	full, err := LoadSkill(globalDir, projectDir, "review")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full.Body, "SECRET_BODY_TOKEN") {
		t.Fatalf("loaded skill body missing: %q", full.Body)
	}

	// Resource output is bounded.
	res, truncated, err := LoadSkillResource(globalDir, projectDir, "review", "references/checklist.md", 64)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(res) > 200 || !strings.Contains(res, "truncated to fit output budget") {
		t.Fatalf("resource not bounded: truncated=%v len=%d content=%q", truncated, len(res), res)
	}

	// Traversal and absolute resource paths are rejected.
	for _, bad := range []string{"../SKILL.md", "../../etc/passwd", "/etc/passwd", "references/../../outside"} {
		if _, _, err := LoadSkillResource(globalDir, projectDir, "review", bad, 1024); err == nil {
			t.Fatalf("expected traversal rejection for %q", bad)
		}
	}
}
