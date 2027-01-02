package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadFileDedupReportsActualRange(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		b.WriteString("line ")
		b.WriteString(string(rune('0' + i%10)))
		b.WriteString("\n")
	}
	if err := os.WriteFile(filepath.Join(root, "data.txt"), []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFileTool(boundary, locks)
	args := json.RawMessage(`{"path":"data.txt","offset":2,"limit":3}`)
	first, err := tool.Execute(context.Background(), sess, args)
	if err != nil || first.IsError {
		t.Fatalf("first read: %+v err=%v", first, err)
	}
	second, err := tool.Execute(context.Background(), sess, args)
	if err != nil || second.IsError {
		t.Fatalf("second read: %+v err=%v", second, err)
	}
	if !strings.Contains(second.Output, "lines 2-4 (10 total lines)") {
		t.Fatalf("dedup message did not report actual range: %q", second.Output)
	}
}

func TestTruncationPreservesUTF8(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	longLine := strings.Repeat("界", 1000) // 3000 bytes, exceeds 2000-byte line cap
	path := filepath.Join(root, "unicode.txt")
	if err := os.WriteFile(path, []byte(longLine+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFileTool(boundary, locks)
	res, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"unicode.txt"}`))
	if err != nil || res.IsError {
		t.Fatalf("read: %+v err=%v", res, err)
	}
	if !utf8.ValidString(res.Output) || !strings.Contains(res.Output, "line truncated") {
		t.Fatalf("read truncation not UTF-8 safe: valid=%v output=%q", utf8.ValidString(res.Output), res.Output)
	}

	bashOut, truncated := formatBashOutput(strings.Repeat("日", 1000))
	if !truncated || !utf8.ValidString(bashOut) || !strings.Contains(bashOut, "line truncated") {
		t.Fatalf("bash line truncation not UTF-8 safe: truncated=%v valid=%v", truncated, utf8.ValidString(bashOut))
	}

	summary := summarizeCommand(strings.Repeat("日", 100), ".")
	if !utf8.ValidString(summary) || len(summary) > 70 {
		t.Fatalf("bash summary not UTF-8/byte safe: %q len=%d", summary, len(summary))
	}

	// A multi-byte rune split across cappedBuffer writes must not leak a partial
	// rune into the retained output.
	buf := &cappedBuffer{maxBytes: 10}
	if _, err := buf.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Write([]byte("日本語日本語")); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(buf.String()) {
		t.Fatalf("cappedBuffer produced invalid UTF-8: %q", buf.String())
	}
}

func FuzzTruncateUTF8Bytes(f *testing.F) {
	f.Add("日本語テキスト", 4)
	f.Add("hello", 3)
	f.Add("", 0)
	f.Fuzz(func(t *testing.T, s string, maxBytes int) {
		if maxBytes < 0 || maxBytes > 1<<20 || len(s) > 20000 {
			return
		}
		if !utf8.ValidString(s) {
			return
		}
		out := truncateUTF8Bytes(s, maxBytes)
		if !utf8.ValidString(out) || len(out) > maxBytes || !strings.HasPrefix(s, out) {
			t.Fatalf("truncateUTF8Bytes(%q, %d) = %q", s, maxBytes, out)
		}
	})
}

func FuzzLimitToolOutputUTF8(f *testing.F) {
	f.Add("hello", 10)
	f.Add(strings.Repeat("日本語の出力", 100), 20)
	f.Fuzz(func(t *testing.T, input string, maxTokens int) {
		if maxTokens < 0 || maxTokens > 2000 || len(input) > 100000 {
			return
		}
		out, truncated := LimitToolOutputWithStatus(input, maxTokens)
		if !utf8.ValidString(out) {
			t.Fatalf("LimitToolOutputWithStatus returned invalid UTF-8 (truncated=%v)", truncated)
		}
		if !truncated && out != input {
			t.Fatalf("untruncated output changed")
		}
	})
}
