package tools

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/provider"
)

func TestLimitToolOutput(t *testing.T) {
	short := "short output"
	if got := LimitToolOutput(short, 100); got != short {
		t.Fatalf("short output changed: %q", got)
	}

	large := "START\n" + strings.Repeat("line of output\n", 5000) + "END"
	limited := LimitToolOutput(large, 100)
	if provider.EstimateTokens(limited) > 100 {
		t.Fatalf("limited output exceeds token budget: %d", provider.EstimateTokens(limited))
	}
	if !strings.Contains(limited, "tool output truncated") {
		t.Fatalf("missing truncation marker: %q", limited)
	}
	if !strings.HasPrefix(limited, "START") || !strings.HasSuffix(limited, "END") {
		t.Fatalf("head/tail were not preserved: %q", limited)
	}

	unicodeOutput := strings.Repeat("日本語の出力\n", 3000)
	limitedUnicode := LimitToolOutput(unicodeOutput, 100)
	if !utf8.ValidString(limitedUnicode) {
		t.Fatal("truncated Unicode output is not valid UTF-8")
	}
	if provider.EstimateTokens(limitedUnicode) > 100 {
		t.Fatalf("Unicode limited output exceeds budget: %d", provider.EstimateTokens(limitedUnicode))
	}
}
