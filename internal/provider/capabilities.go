package provider

import (
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// ModelCapabilities is the provider-independent view of limits and features
// for a model. Agent logic consumes this structure rather than inspecting
// vendor-specific wire details.
type ModelCapabilities struct {
	ContextWindow   int
	MaxOutputTokens int
	API             string
	SupportsTools   bool
	SupportsStream  bool
}

// ResolveModelCapabilities resolves explicit per-model configuration with safe
// defaults. Provider adapters still validate API selections because endpoint
// names are provider-specific.
func ResolveModelCapabilities(model string, profile config.ThinkingProfile, fallbackContext, fallbackMaxOutput int) ModelCapabilities {
	ctx := profile.ContextWindow
	if ctx <= 0 {
		ctx = fallbackContext
	}
	if ctx <= 0 {
		ctx = config.InferContextWindow(model)
	}
	if ctx <= 0 {
		ctx = 128000
	}
	maxOut := profile.MaxOutputTokens
	if maxOut <= 0 {
		maxOut = fallbackMaxOutput
	}
	caps := ModelCapabilities{
		ContextWindow:   ctx,
		MaxOutputTokens: maxOut,
		API:             strings.TrimSpace(profile.API),
		SupportsTools:   true,
		SupportsStream:  true,
	}
	if profile.SupportsTools != nil {
		caps.SupportsTools = *profile.SupportsTools
	}
	if profile.SupportsStreaming != nil {
		caps.SupportsStream = *profile.SupportsStreaming
	}
	return caps
}

func validateCommonRequest(p Provider, req ChatRequest) error {
	profile := req.ThinkingProfile
	if profile.SupportsStreaming != nil && !*profile.SupportsStreaming {
		return &UnsupportedCapabilityError{Provider: p.Name(), Model: req.Model, Capability: "streaming", Detail: "model is configured as non-streaming"}
	}
	if len(req.Tools) > 0 && profile.SupportsTools != nil && !*profile.SupportsTools {
		return &UnsupportedCapabilityError{Provider: p.Name(), Model: req.Model, Capability: "tools", Detail: "model is configured without tool-call support"}
	}
	if req.MaxTokens < 0 {
		return fmt.Errorf("max_tokens must not be negative")
	}
	// Per-model output ceilings are enforced when encoding wire payloads via
	// resolvedMaxTokens; validateCommonRequest only rejects invalid requests.
	return nil
}

func resolvedMaxTokens(req ChatRequest, defaultMax int) int {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMax
	}
	if req.ThinkingProfile.MaxOutputTokens > 0 && (maxTokens <= 0 || maxTokens > req.ThinkingProfile.MaxOutputTokens) {
		maxTokens = req.ThinkingProfile.MaxOutputTokens
	}
	return maxTokens
}
