package provider

import (
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// ResolvedThinking holds effective reasoning parameters for a model request.
type ResolvedThinking struct {
	Supported       bool
	Level           ThinkingLevel
	ReasoningEffort string
	BudgetTokens    int
}

// DetectThinkingCapabilities infers supported thinking levels from model ID
// and applies explicit overrides from config.json.
func DetectThinkingCapabilities(model string, profile config.ThinkingProfile) []ThinkingLevel {
	if len(profile.ThinkingLevels) > 0 {
		out := make([]ThinkingLevel, 0, len(profile.ThinkingLevels))
		seen := make(map[ThinkingLevel]bool)
		for _, raw := range profile.ThinkingLevels {
			lvl := ParseThinkingLevel(raw)
			if !seen[lvl] {
				seen[lvl] = true
				out = append(out, lvl)
			}
		}
		return out
	}

	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "claude-3-7"),
		strings.Contains(m, "claude-sonnet-4"),
		strings.Contains(m, "claude-opus-4"),
		strings.Contains(m, "claude-haiku-4"),
		strings.Contains(m, "claude-opus-5"),
		strings.Contains(m, "claude-sonnet-5"),
		strings.Contains(m, "claude-haiku-5"),
		strings.Contains(m, "claude-fable"),
		strings.Contains(m, "claude-5"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingMax}
	case strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"),
		strings.Contains(m, "/o1"),
		strings.Contains(m, "/o3"),
		strings.Contains(m, "/o4"),
		strings.Contains(m, "gpt-5"),
		strings.Contains(m, "gpt-6"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh}
	case strings.Contains(m, "deepseek-v4"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingHigh, ThinkingMax}
	case strings.Contains(m, "glm-5"),
		strings.Contains(m, "glm-4.5"),
		strings.Contains(m, "glm-4-5"),
		strings.Contains(m, "glm-4.6"),
		strings.Contains(m, "glm-4-6"),
		strings.Contains(m, "glm-4.7"),
		strings.Contains(m, "glm-4-7"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingHigh, ThinkingMax}
	case strings.Contains(m, "kimi-k3"),
		strings.Contains(m, "minimax-m2"),
		strings.Contains(m, "minimax-m3"),
		strings.Contains(m, "gemini-2.5"),
		strings.Contains(m, "gemini-3"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh}
	case strings.Contains(m, "deepseek-r1"),
		strings.Contains(m, "deepseek-reasoner"),
		strings.Contains(m, "qwq"),
		strings.Contains(m, "thinking"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh}
	default:
		return []ThinkingLevel{ThinkingNone}
	}
}

// ResolveThinking computes vendor-ready effort and token budget settings.
func ResolveThinking(model string, requested ThinkingLevel, profile config.ThinkingProfile) ResolvedThinking {
	supported := DetectThinkingCapabilities(model, profile)
	canThink := false
	for _, s := range supported {
		if s != ThinkingNone {
			canThink = true
			break
		}
	}

	level := requested
	if level == "" && profile.ReasoningEffort != "" {
		level = ParseThinkingLevel(profile.ReasoningEffort)
	}
	if level == "" {
		level = ThinkingNone
	}

	if !canThink && profile.BudgetTokens <= 0 && profile.ReasoningEffort == "" {
		return ResolvedThinking{Supported: false, Level: ThinkingNone}
	}

	if level == ThinkingNone {
		return ResolvedThinking{Supported: canThink, Level: ThinkingNone}
	}

	// Clamp to highest supported level if model defines explicit non-none levels.
	if len(supported) > 0 && !containsLevel(supported, level) {
		level = highestLevel(supported)
	}

	effort := mapLevelToEffort(level)
	if profile.ReasoningEffort != "" && requested == "" {
		effort = strings.ToLower(strings.TrimSpace(profile.ReasoningEffort))
	}

	budget := mapLevelToBudget(level)
	if profile.BudgetTokens > 0 && requested == "" {
		budget = profile.BudgetTokens
	}

	return ResolvedThinking{
		Supported:       true,
		Level:           level,
		ReasoningEffort: effort,
		BudgetTokens:    budget,
	}
}

func containsLevel(levels []ThinkingLevel, target ThinkingLevel) bool {
	for _, l := range levels {
		if l == target {
			return true
		}
	}
	return false
}

func highestLevel(levels []ThinkingLevel) ThinkingLevel {
	rank := map[ThinkingLevel]int{
		ThinkingNone:   0,
		ThinkingLow:    1,
		ThinkingMedium: 2,
		ThinkingHigh:   3,
		ThinkingXHigh:  4,
		ThinkingMax:    5,
	}
	best := ThinkingNone
	for _, l := range levels {
		if rank[l] > rank[best] {
			best = l
		}
	}
	return best
}

func mapLevelToEffort(level ThinkingLevel) string {
	switch level {
	case ThinkingLow:
		return "low"
	case ThinkingMedium:
		return "medium"
	case ThinkingHigh:
		return "high"
	case ThinkingXHigh:
		return "xhigh"
	case ThinkingMax:
		return "max"
	default:
		return ""
	}
}

func mapLevelToBudget(level ThinkingLevel) int {
	switch level {
	case ThinkingLow:
		return 2048
	case ThinkingMedium:
		return 8192
	case ThinkingHigh:
		return 16384
	case ThinkingXHigh:
		return 24576
	case ThinkingMax:
		return 32768
	default:
		return 0
	}
}

// NormalizeMessagesForVendor strips or filters assistant thinking blocks when
// switching between model vendors mid-session without mutating historical
// assistant text content.
func NormalizeMessagesForVendor(msgs []Message, target Vendor) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		copied := m
		if len(m.ToolCalls) > 0 {
			copied.ToolCalls = append([]ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			copied.ToolResults = append([]ToolResult(nil), m.ToolResults...)
		}
		if len(m.Thinking) == 0 {
			out[i] = copied
			continue
		}

		var nativeBlocks []ThinkingBlock
		for _, tb := range m.Thinking {
			switch target {
			case VendorAnthropic:
				if tb.Vendor == VendorAnthropic && tb.Signature != "" {
					nativeBlocks = append(nativeBlocks, tb)
				}
			case VendorOpenAI:
				if tb.Vendor == VendorOpenAI {
					nativeBlocks = append(nativeBlocks, tb)
				}
			}
		}

		copied.Thinking = nativeBlocks
		out[i] = copied
	}
	return out
}
