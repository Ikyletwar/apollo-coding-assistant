package provider

import (
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
)

func hasThinkingLevel(levels []ThinkingLevel, want ThinkingLevel) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}

func TestThinkingFallbacksForModernModelFamilies(t *testing.T) {
	cfg := config.Default()
	cases := []struct {
		model      string
		wantLevels []ThinkingLevel
	}{
		{"deepseek-v4-1-flash-1214", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingHigh, ThinkingMax}},
		{"deepseek/deepseek-v4.1-flash-1214", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingHigh, ThinkingMax}},
		{"openai/gpt-6-luna", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh}},
		{"anthropic/claude-fable-5", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingMax}},
		{"zai/glm-5.3", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingHigh, ThinkingMax}},
		{"moonshot/kimi-k3", []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh}},
	}
	for _, tc := range cases {
		levels := DetectThinkingCapabilities(tc.model, cfg.ModelThinkingProfile(tc.model))
		for _, want := range tc.wantLevels {
			if !hasThinkingLevel(levels, want) {
				t.Errorf("%s: missing level %s in %v", tc.model, want, levels)
			}
		}
	}

	for _, model := range []string{"serambi-router-v1", "meta/llama-3.3-70b", "gpt-4o-mini"} {
		levels := DetectThinkingCapabilities(model, cfg.ModelThinkingProfile(model))
		if len(levels) != 1 || levels[0] != ThinkingNone {
			t.Errorf("%s: expected unsupported reasoning (none only), got %v", model, levels)
		}
	}
}

func TestResolveThinkingUsesCatalogMetadataAndMaxEffort(t *testing.T) {
	profile := config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "high", "max"}}
	res := ResolveThinking("deepseek-v4-1-flash-1214", ThinkingMax, profile)
	if !res.Supported || res.Level != ThinkingMax || res.ReasoningEffort != "max" {
		t.Fatalf("max effort resolution = %+v", res)
	}
	res = ResolveThinking("deepseek-v4-1-flash-1214", ThinkingLow, profile)
	if !res.Supported || res.ReasoningEffort != "low" {
		t.Fatalf("low effort resolution = %+v", res)
	}

	claude := config.ThinkingProfile{ThinkingLevels: []string{"low", "medium", "high", "xhigh", "max"}}
	res = ResolveThinking("claude-fable-5", ThinkingXHigh, claude)
	if !res.Supported || res.Level != ThinkingXHigh || res.ReasoningEffort != "xhigh" {
		t.Fatalf("xhigh effort resolution = %+v", res)
	}
}
