package provider

import (
	"math"
	"strings"
)

const charsPerCodeToken = 3.5

// EstimateTokens provides a fast, zero-dependency token estimate (~3.5 chars/token
// tuned for code + mixed English/Indonesian prose).
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	// Count runes rather than raw bytes so multi-byte UTF-8 isn't over-penalized.
	runeCount := 0
	for range text {
		runeCount++
	}
	est := int(math.Ceil(float64(runeCount) / charsPerCodeToken))
	if est < 1 {
		return 1
	}
	return est
}

// EstimateRequestTokens computes local fallback input tokens for a ChatRequest
// when an upstream provider omits usage metadata.
func EstimateRequestTokens(req ChatRequest) int {
	total := 0
	if req.SystemPrefix != "" {
		total += EstimateTokens(req.SystemPrefix) + 4
	}
	if req.SystemSuffix != "" {
		total += EstimateTokens(req.SystemSuffix) + 4
	}
	for _, t := range req.Tools {
		total += EstimateTokens(t.Name) + EstimateTokens(t.Description) + EstimateTokens(string(t.Parameters)) + 8
	}
	for _, m := range req.Messages {
		total += 4 // per-message framing overhead
		total += EstimateTokens(m.Content)
		for _, tb := range m.Thinking {
			total += EstimateTokens(tb.Text)
		}
		for _, tc := range m.ToolCalls {
			total += EstimateTokens(tc.Name) + EstimateTokens(string(tc.Arguments)) + 6
		}
		for _, tr := range m.ToolResults {
			total += EstimateTokens(tr.Content) + 6
		}
	}
	return total
}

// HybridTokenCounter reconciles ground-truth upstream API usage with local
// estimation when partial or missing usage fields occur.
type HybridTokenCounter struct {
	TotalInput      int
	TotalOutput     int
	TotalReasoning  int
	TotalCacheRead  int
	TotalCacheWrite int
	LastContextUsed int
}

// Record merges actual API usage (when available) or falls back to local
// estimation for missing counters.
func (c *HybridTokenCounter) Record(req ChatRequest, assistantOutput string, thinkingOutput string, actual *Usage) Usage {
	var u Usage
	if actual != nil && (actual.InputTokens > 0 || actual.OutputTokens > 0 || actual.ReasoningTokens > 0 || actual.CacheReadTokens > 0) {
		u = *actual
		if u.InputTokens == 0 {
			u.InputTokens = EstimateRequestTokens(req)
			u.Estimated = true
		}
		if u.OutputTokens == 0 && strings.TrimSpace(assistantOutput) != "" {
			u.OutputTokens = EstimateTokens(assistantOutput)
			u.Estimated = true
		}
		if u.ReasoningTokens == 0 && strings.TrimSpace(thinkingOutput) != "" {
			u.ReasoningTokens = EstimateTokens(thinkingOutput)
			u.Estimated = true
		}
	} else {
		u = Usage{
			InputTokens:     EstimateRequestTokens(req),
			OutputTokens:    EstimateTokens(assistantOutput),
			ReasoningTokens: EstimateTokens(thinkingOutput),
			Estimated:       true,
		}
	}

	c.TotalInput += u.InputTokens
	c.TotalOutput += u.OutputTokens
	c.TotalReasoning += u.ReasoningTokens
	c.TotalCacheRead += u.CacheReadTokens
	c.TotalCacheWrite += u.CacheWriteTokens
	c.LastContextUsed = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens + u.ReasoningTokens
	return u
}
