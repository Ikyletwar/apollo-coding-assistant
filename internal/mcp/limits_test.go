package mcp

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDescriptionUnicodeLimit(t *testing.T) {
	got := truncateDescription(strings.Repeat("日本語", 100), 20)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 20 || !strings.HasSuffix(got, "...") {
		t.Fatalf("description=%q", got)
	}
}
