package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
)

func TestWireOutputLimits(t *testing.T) {
	for _, tc := range []struct {
		name, family, field string
		thinking            bool
	}{
		{"compatible", "openai", "max_tokens", false},
		{"completion", "openai", "max_completion_tokens", false},
		{"anthropic", "anthropic", "max_tokens", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if body[tc.field] != float64(2048) {
					t.Errorf("wire = %+v", body)
				}
				if tc.field == "max_completion_tokens" && body["max_tokens"] != nil {
					t.Error("both limits encoded")
				}
				if tc.thinking {
					thinking, _ := body["thinking"].(map[string]any)
					if thinking["budget_tokens"] != float64(2047) {
						t.Errorf("thinking = %+v", thinking)
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
			}))
			defer srv.Close()
			profile := config.ThinkingProfile{MaxOutputTokens: 2048}
			if tc.field == "max_completion_tokens" {
				profile.MaxTokensField = tc.field
			}
			var p Provider = NewOpenAIProvider("compatible", srv.URL, "", srv.Client())
			req := ChatRequest{Model: "test", MaxTokens: 4096, ThinkingProfile: profile}
			if tc.thinking {
				p = NewAnthropicProvider("anthropic", srv.URL, "", srv.Client())
				req.Model = "claude-sonnet-4"
				req.ThinkingLevel = ThinkingHigh
			}
			stream, err := p.ChatStream(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			for range stream {
			}
		})
	}
}

func TestAnthropicThinkingRejectsSmallCeiling(t *testing.T) {
	p := NewAnthropicProvider("anthropic", "http://invalid", "", nil)
	_, err := p.ChatStream(context.Background(), ChatRequest{Model: "claude-sonnet-4", MaxTokens: 1024, ThinkingLevel: ThinkingHigh})
	if err == nil {
		t.Fatal("expected explicit ceiling error")
	}
}
