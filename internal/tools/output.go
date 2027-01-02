package tools

import (
	"strings"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/provider"
)

// DefaultToolOutputTokenLimit bounds a single tool result before it enters
// model history or SQLite persistence. It is intentionally generous for normal
// work while preventing one result from consuming a large context window.
const DefaultToolOutputTokenLimit = 12000

// LimitToolOutput bounds output using the same token heuristic as request
// estimation. It keeps the beginning and end of oversized output so both setup
// context and final results remain visible, with an explicit omission marker.
func LimitToolOutput(output string, maxTokens int) string {
	limited, _ := LimitToolOutputWithStatus(output, maxTokens)
	return limited
}

// LimitToolOutputWithStatus is LimitToolOutput with an explicit truncated flag
// for structured diagnostics.
func LimitToolOutputWithStatus(output string, maxTokens int) (string, bool) {
	if maxTokens <= 0 {
		maxTokens = DefaultToolOutputTokenLimit
	}
	if provider.EstimateTokens(output) <= maxTokens {
		return output, false
	}
	runes := []rune(output)
	marker := "\n... [tool output truncated to fit context budget] ...\n"
	// Three characters per token is deliberately below the provider heuristic
	// (3.5) to leave room for the marker and framing overhead.
	budget := maxTokens*3 - len([]rune(marker))
	if budget <= 0 {
		limit := maxTokens * 3
		if limit < 0 {
			limit = 0
		}
		if limit > len(runes) {
			limit = len(runes)
		}
		return string(runes[:limit]), true
	}
	head := budget * 2 / 3
	tail := budget - head
	head = min(head, len(runes))
	tail = min(tail, len(runes)-head)
	if tail < 0 {
		tail = 0
	}
	return string(runes[:head]) + marker + string(runes[len(runes)-tail:]), true
}

// truncateUTF8Bytes returns the longest prefix of s that is at most maxBytes
// bytes and does not split a UTF-8 rune.
func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// FrameUntrustedToolOutput wraps tool, skill, file, or MCP content in explicit
// trust tags so the model can distinguish untrusted data from harness policy.
func FrameUntrustedToolOutput(toolName, output string) string {
	name := strings.TrimSpace(toolName)
	if name == "" {
		name = "tool"
	}
	replacer := strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")
	return "<untrusted_tool_result tool=\"" + replacer.Replace(name) + "\" trust=\"untrusted\">\n" +
		output +
		"\n</untrusted_tool_result>"
}
