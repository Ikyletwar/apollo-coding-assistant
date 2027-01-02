package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDefaultPromptCapAndUnlimitedOptOut(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	giant := strings.Repeat("x", defaultMaxPromptChars*2)

	sp, err := Build(BuildOptions{GlobalConfigDir: globalDir, ProjectRoot: projectDir, ExtraSystem: giant})
	if err != nil {
		t.Fatal(err)
	}
	if !sp.Truncated {
		t.Fatal("expected default prompt cap to mark prompt truncated")
	}
	if len(sp.CacheablePrefix) > defaultMaxPromptChars {
		t.Fatalf("default prompt cap exceeded: %d > %d", len(sp.CacheablePrefix), defaultMaxPromptChars)
	}
	if !strings.Contains(sp.CacheablePrefix, "system prompt truncated to configured character cap") {
		t.Fatalf("missing prompt cap marker: %q", sp.CacheablePrefix[len(sp.CacheablePrefix)-120:])
	}

	unlimited, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
		ExtraSystem:     giant,
		MaxPromptChars:  -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if unlimited.Truncated {
		t.Fatal("negative MaxPromptChars should be explicit unlimited opt-out")
	}
	if len(unlimited.CacheablePrefix) <= defaultMaxPromptChars || !strings.Contains(unlimited.CacheablePrefix, giant) {
		t.Fatalf("unlimited prompt was still capped: len=%d", len(unlimited.CacheablePrefix))
	}
}

func TestInstructionReadBoundAndNonGitAncestorBoundary(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "project")
	if err := os.MkdirAll(child, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "AGENTS.md"), []byte("PARENT-UNRELATED-RULE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "AGENTS.md"), []byte("CHILD-RULE"), 0644); err != nil {
		t.Fatal(err)
	}

	// Without a .git repository boundary, parent instructions must not be loaded.
	inst, err := LoadInstructions(t.TempDir(), child)
	if err != nil {
		t.Fatal(err)
	}
	if len(inst.ProjectFiles) != 1 || inst.ProjectFiles[0].Content != "CHILD-RULE" {
		t.Fatalf("non-git ancestor instruction leaked or child missing: %+v", inst.ProjectFiles)
	}
	if strings.Contains(inst.ProjectContent, "PARENT-UNRELATED") {
		t.Fatal("unrelated parent AGENTS.md was loaded outside a git repository")
	}

	// A repository .git boundary still enables root -> nested loading.
	if err := os.MkdirAll(filepath.Join(parent, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	instGit, err := LoadInstructions(t.TempDir(), child)
	if err != nil {
		t.Fatal(err)
	}
	if len(instGit.ProjectFiles) != 2 || !strings.Contains(instGit.ProjectFiles[0].Content, "PARENT-UNRELATED-RULE") {
		t.Fatalf("git-root hierarchy not loaded: %+v", instGit.ProjectFiles)
	}

	// Giant instruction files are bounded at read time before token budgeting.
	hugeRoot := t.TempDir()
	hugeContent := strings.Repeat("A", MaxInstructionFileBytes+32*1024)
	if err := os.WriteFile(filepath.Join(hugeRoot, "AGENTS.md"), []byte(hugeContent), 0644); err != nil {
		t.Fatal(err)
	}
	sp, err := Build(BuildOptions{
		GlobalConfigDir:      t.TempDir(),
		ProjectRoot:          hugeRoot,
		MaxInstructionTokens: -1,
		MaxPromptChars:       -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sp.Instructions.ProjectFiles) != 1 {
		t.Fatalf("expected one project instruction file, got %+v", sp.Instructions.ProjectFiles)
	}
	file := sp.Instructions.ProjectFiles[0]
	if !file.Truncated || len(file.Content) > MaxInstructionFileBytes+200 {
		t.Fatalf("instruction file read not bounded: truncated=%v len=%d", file.Truncated, len(file.Content))
	}
	if !strings.Contains(file.Content, "instruction file truncated to fit read limit") {
		t.Fatalf("missing instruction read truncation marker: %q", file.Content[len(file.Content)-160:])
	}
}

func TestPromptTrustTagsAndSkillBounds(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(globalDir, "AGENTS.md"), []byte("GLOBAL-RULE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "AGENTS.md"), []byte("PROJECT-RULE"), 0644); err != nil {
		t.Fatal(err)
	}

	// Giant skill definition is bounded both at read time and at body output.
	skillDir := filepath.Join(projectDir, ".apollo", "skills", "huge")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0755); err != nil {
		t.Fatal(err)
	}
	longDesc := strings.Repeat("日本語-description ", 1000)
	body := strings.Repeat("body-\n", 70000)
	skillMD := "---\nname: huge\ndescription: " + longDesc + "\n---\n" + body
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "references", "guide.md"), []byte("guide"), 0644); err != nil {
		t.Fatal(err)
	}
	report, err := DiscoverSkillsReport(globalDir, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	var hugeMeta *SkillMeta
	for i := range report.Skills {
		if report.Skills[i].Name == "huge" {
			hugeMeta = &report.Skills[i]
		}
	}
	if hugeMeta == nil {
		t.Fatalf("huge skill missing: %+v", report)
	}
	if !utf8.ValidString(hugeMeta.Description) || utf8.RuneCountInString(hugeMeta.Description) > maxSkillDescriptionChars {
		t.Fatalf("skill description not capped/valid: runes=%d", utf8.RuneCountInString(hugeMeta.Description))
	}
	loaded, err := LoadSkill(globalDir, projectDir, "huge")
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.BodyTruncated || !utf8.ValidString(loaded.Body) || len(loaded.Body) > MaxSkillBodyBytes+200 {
		t.Fatalf("loaded skill body not bounded: truncated=%v len=%d", loaded.BodyTruncated, len(loaded.Body))
	}

	// Prompt index caps descriptions, resource listings, total index size, and
	// wraps repository instructions/skill metadata in trust tags.
	many := make([]SkillMeta, 0, 200)
	for i := 0; i < 200; i++ {
		meta := SkillMeta{
			Name:        "skill-" + strings.Repeat("a", 1) + "-" + string(rune('a'+i%26)),
			Description: strings.Repeat("desc ", 200),
		}
		for j := 0; j < 30; j++ {
			meta.Resources = append(meta.Resources, SkillResource{Path: strings.Repeat("dir/", 20) + "file.md"})
		}
		many = append(many, meta)
	}
	sp, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
		Skills:          many,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<untrusted_content kind="global-instructions" trust="untrusted">`,
		`<untrusted_content kind="project-instructions" trust="untrusted">`,
		`<untrusted_content kind="skill-index" trust="untrusted">`,
		"skill index truncated to fit metadata budget",
		"(+10 more)",
	} {
		if !strings.Contains(sp.CacheablePrefix, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
	if !sp.Truncated || len(sp.CacheablePrefix) > defaultMaxPromptChars {
		t.Fatalf("skill index prompt not bounded: truncated=%v len=%d", sp.Truncated, len(sp.CacheablePrefix))
	}
	if strings.Contains(sp.CacheablePrefix, strings.Repeat("desc ", 200)) {
		t.Fatal("unbounded skill description leaked into prompt")
	}

	// Huge SKILLS.md indexes are read bounded and entry-capped.
	idx := strings.Repeat("- skill: description\n", 100000)
	if len(parseSkillsIndex(idx)) > maxSkillIndexEntries {
		t.Fatalf("skill index entries not capped: %d", len(parseSkillsIndex(idx)))
	}
}
