package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func promptBenchmarkFixture(b testing.TB) BuildOptions {
	b.Helper()
	globalDir := b.TempDir()
	projectDir := b.TempDir()
	if err := os.WriteFile(filepath.Join(globalDir, "AGENT.md"), []byte(strings.Repeat("Global convention line.\n", 20)), 0600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "AGENT.md"), []byte(strings.Repeat("Project architecture detail and coding convention.\n", 60)), 0644); err != nil {
		b.Fatal(err)
	}
	skills := make([]SkillMeta, 0, 20)
	for i := 0; i < 20; i++ {
		meta := SkillMeta{
			Name:        fmt.Sprintf("skill-%02d", i),
			Description: strings.Repeat("Concise workflow description. ", 5),
		}
		for j := 0; j < 8; j++ {
			meta.Resources = append(meta.Resources, SkillResource{
				Path: fmt.Sprintf("references/guide-%02d.md", j),
				Size: 2048,
			})
		}
		skills = append(skills, meta)
	}
	return BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
		Skills:          skills,
	}
}

func BenchmarkBuildPromptTypical(b *testing.B) {
	opts := promptBenchmarkFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Build(opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBuildPromptCappedWorstCase(b *testing.B) {
	opts := promptBenchmarkFixture(b)
	opts.ExtraSystem = strings.Repeat("x", defaultMaxPromptChars*2)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sp, err := Build(opts)
		if err != nil {
			b.Fatal(err)
		}
		if len(sp.CacheablePrefix) > defaultMaxPromptChars {
			b.Fatal("prompt cap exceeded")
		}
	}
}

func TestPromptBaselineFixtureIsBounded(t *testing.T) {
	opts := promptBenchmarkFixture(t)
	sp, err := Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	if sp.Truncated {
		t.Fatal("typical bounded fixture should not truncate")
	}
	if len(sp.CacheablePrefix) > defaultMaxPromptChars {
		t.Fatalf("typical prompt exceeds cap: %d", len(sp.CacheablePrefix))
	}
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("skill-%02d", i)
		if strings.Count(sp.CacheablePrefix, name) != 1 {
			t.Fatalf("expected exactly one entry for %s, got %d", name, strings.Count(sp.CacheablePrefix, name))
		}
	}
	t.Logf("typical prompt fixture: %d bytes (%.1f%% of %d char cap)", len(sp.CacheablePrefix), 100*float64(len(sp.CacheablePrefix))/float64(defaultMaxPromptChars), defaultMaxPromptChars)
}
