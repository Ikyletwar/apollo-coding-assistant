package agent

import (
	"strings"
	"testing"
)

func TestFormatSuffixPinsAppearOnceAndReplaceBasePins(t *testing.T) {
	base := "Project suffix\n\n# Pinned Session Context\n1. stale pin\n2. keep me\n"
	got := formatSuffix(base, []string{"keep me", " keep me ", "new pin"})
	if strings.Count(got, "keep me") != 1 || strings.Count(got, "new pin") != 1 {
		t.Fatalf("pins were duplicated: %q", got)
	}
	if strings.Contains(got, "stale pin") {
		t.Fatalf("old pinned block was not replaced: %q", got)
	}
	if !strings.Contains(got, "Project suffix") {
		t.Fatalf("base suffix lost: %q", got)
	}
	if got := formatSuffix(base, nil); !strings.Contains(got, "stale pin") {
		t.Fatalf("base suffix should be preserved when agent has no pins: %q", got)
	}
}

func TestEffectiveSuffixAndRestoreKeepPinsSingleCopy(t *testing.T) {
	ag := New(Config{
		SystemSuffix: "# Pinned Session Context (Must Always Be Preserved)\n1. base pin\n",
	})
	ag.SetPins([]string{"runtime pin", "runtime pin"})
	got := ag.effectiveSuffix()
	if strings.Count(got, "runtime pin") != 1 || strings.Count(got, "base pin") != 0 {
		t.Fatalf("runtime suffix pins not deduplicated: %q", got)
	}
	ag.RestoreSession("s1", nil, []string{"restored pin", "restored pin"}, 1)
	got = ag.effectiveSuffix()
	if strings.Count(got, "restored pin") != 1 {
		t.Fatalf("restored suffix pins not deduplicated: %q", got)
	}
}
