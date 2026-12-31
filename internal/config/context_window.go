package config

import "strings"

const defaultContextWindow = 128000

// InferContextWindow returns a best-effort context window for a model ID when
// neither explicit configuration nor provider metadata supplies one. Unknown
// models return 0 so callers can apply their own fallback.
func InferContextWindow(model string) int {
	id := normalizeModelID(model)
	if id == "" {
		return 0
	}
	// Explicit long-context variants such as claude-sonnet-4[1m] or
	// gemini-2.5-pro-1m expose their extension in the model ID.
	if hasLongContextMarker(id) {
		return 1_000_000
	}
	switch {
	case strings.Contains(id, "claude"):
		if strings.Contains(id, "claude-2") {
			return 100_000
		}
		// 2026 Claude 5 / Fable families ship 1M context windows; older
		// Claude 3/4 models remain at 200k unless marked [1m].
		if strings.Contains(id, "claude-5") ||
			strings.Contains(id, "claude-opus-5") ||
			strings.Contains(id, "claude-sonnet-5") ||
			strings.Contains(id, "claude-haiku-5") ||
			strings.Contains(id, "claude-fable-5") {
			return 1_000_000
		}
		return 200_000
	case strings.Contains(id, "gpt-6"):
		return 1_000_000
	case strings.Contains(id, "gpt-5.6") || strings.Contains(id, "gpt-5-6"):
		return 1_000_000
	case strings.Contains(id, "gpt-5"):
		return 400_000
	case strings.Contains(id, "gpt-4.1") || strings.Contains(id, "gpt-4-1"):
		return 1_047_576
	case strings.Contains(id, "gpt-4o") || strings.Contains(id, "gpt-4-turbo"):
		return 128_000
	case strings.Contains(id, "gpt-4"):
		if strings.Contains(id, "32k") {
			return 32_768
		}
		return 8_192
	case strings.Contains(id, "gpt-3.5"):
		return 16_385
	case strings.HasPrefix(id, "o1") || strings.HasPrefix(id, "o3") || strings.HasPrefix(id, "o4"):
		return 200_000
	case strings.Contains(id, "deepseek"):
		if strings.Contains(id, "v4") {
			return 1_000_000
		}
		return 128_000
	case strings.Contains(id, "kimi"):
		if strings.Contains(id, "k3") {
			return 1_000_000
		}
		return 256_000
	case strings.Contains(id, "glm"):
		if strings.Contains(id, "glm-5") {
			return 1_000_000
		}
		if strings.Contains(id, "glm-4.5") || strings.Contains(id, "glm-4-5") ||
			strings.Contains(id, "glm-4.6") || strings.Contains(id, "glm-4-6") {
			return 200_000
		}
		return 128_000
	case strings.Contains(id, "minimax"):
		if strings.Contains(id, "m3") {
			return 1_000_000
		}
		return 200_000
	case strings.Contains(id, "gemini"):
		return 1_000_000
	case strings.Contains(id, "qwen"):
		return 128_000
	case strings.Contains(id, "grok"):
		return 256_000
	case strings.Contains(id, "mistral") || strings.Contains(id, "mixtral") || strings.Contains(id, "codestral"):
		return 128_000
	case strings.Contains(id, "llama"):
		return 128_000
	case strings.Contains(id, "command-r"):
		return 128_000
	case strings.Contains(id, "stabil-"):
		return 200_000
	}
	return 0
}

func normalizeModelID(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	id = strings.ReplaceAll(id, "_", "-")
	return strings.TrimSpace(id)
}

func hasLongContextMarker(id string) bool {
	for _, marker := range []string{"[1m]", "(1m)", "-1m", ":1m", "1m-context", "1000k"} {
		if strings.Contains(id, marker) {
			return true
		}
	}
	return false
}
