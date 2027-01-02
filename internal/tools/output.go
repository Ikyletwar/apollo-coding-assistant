package tools

import (
	"strings"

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
	if maxTokens <= 0 {
		maxTokens = DefaultToolOutputTokenLimit
	}
	if provider.EstimateTokens(output) <= maxTokens {
		return output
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
		return string(runes[:limit])
	}
	head := budget * 2 / 3
	tail := budget - head
	head = min(head, len(runes))
	tail = min(tail, len(runes)-head)
	if tail < 0 {
		tail = 0
	}
	return string(runes[:head]) + marker + string(runes[len(runes)-tail:])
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
