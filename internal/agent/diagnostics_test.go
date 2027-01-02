package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type hugeTool struct{}

func (hugeTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{Name: "huge_tool", Description: "returns a large output", Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (hugeTool) Execute(context.Context, *tools.SessionContext, json.RawMessage) (tools.ExecResult, error) {
	return tools.ExecResult{Output: strings.Repeat("x", 100000), Summary: "Huge output produced"}, nil
}

func TestDiagnosticFieldsRedactionDebugLogAndTiming(t *testing.T) {
	const secret = "sk-diagnostic-secret-123456789"
	const promptSecret = "CONFIDENTIAL_PROMPT_BODY"
	const fileBody = "CONFIDENTIAL_FILE_BODY"

	root := t.TempDir()
	boundary, err := tools.NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := tools.NewFileLockMap()
	reg, err := tools.NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(hugeTool{}); err != nil {
		t.Fatal(err)
	}

	writeArgs, _ := json.Marshal(map[string]string{"path": "secret.txt", "content": fileBody})
	prov := &scriptedProvider{fn: func(_ context.Context, callNum int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
		switch callNum {
		case 1:
			return nil, &provider.HTTPStatusError{StatusCode: 503, Body: "upstream key " + secret + " busy"}
		case 2:
			return []provider.StreamEvent{
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: writeArgs}},
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "h1", Name: "huge_tool", Arguments: json.RawMessage(`{}`)}},
				{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 120, OutputTokens: 30}},
				{Type: provider.EventDone},
			}, nil
		default:
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "done"},
				{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 150, OutputTokens: 10}},
				{Type: provider.EventDone},
			}, nil
		}
	}}

	var debugLog bytes.Buffer
	ag := New(Config{
		Provider:       prov,
		Registry:       reg,
		Boundary:       boundary,
		Locks:          locks,
		ActiveModel:    "m",
		PermissionMode: tools.ModeNormal,
		DebugLog:       &debugLog,
		Approve: func(_ context.Context, req tools.ApprovalRequest) (bool, error) {
			return req.ToolName == "write_file", nil
		},
	})
	ag.SetSecretValues([]string{secret})

	var retryDiag, usageEvent, compactDiag *Event
	var writeEnd, hugeEnd *Event
	_, err = ag.Run(context.Background(), promptSecret, func(ev Event) {
		cp := ev
		switch {
		case ev.Type == EventDiagnostic && ev.Kind == "stream_retry":
			retryDiag = &cp
		case ev.Type == EventUsage && ev.ActualTokens > 0 && usageEvent == nil:
			usageEvent = &cp
		case ev.Type == EventToolEnd && ev.ToolCall != nil && ev.ToolCall.Name == "write_file":
			writeEnd = &cp
		case ev.Type == EventToolEnd && ev.ToolCall != nil && ev.ToolCall.Name == "huge_tool":
			hugeEnd = &cp
		case ev.Type == EventCompact:
			compactDiag = &cp
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if retryDiag == nil {
		t.Fatal("missing stream_retry diagnostic")
	}
	if retryDiag.RequestID == "" || retryDiag.Generation == 0 || retryDiag.Attempt != 1 ||
		retryDiag.EstimatedTokens <= 0 || retryDiag.ProviderErrorClass != "server" || retryDiag.Duration <= 0 {
		t.Fatalf("retry diagnostic fields incomplete: %+v", retryDiag)
	}
	if usageEvent == nil || usageEvent.RequestID == "" || usageEvent.ActualTokens == 0 || usageEvent.EstimatedTokens == 0 || usageEvent.Duration <= 0 {
		t.Fatalf("usage event fields incomplete: %+v", usageEvent)
	}
	if writeEnd == nil || writeEnd.ApprovalSource != "user" || writeEnd.Duration <= 0 || writeEnd.RequestID == "" {
		t.Fatalf("write tool event fields incomplete: %+v", writeEnd)
	}
	if hugeEnd == nil || hugeEnd.TruncationReason != "tool_output_limit" {
		t.Fatalf("huge tool truncation reason missing: %+v", hugeEnd)
	}
	if compactDiag != nil {
		t.Fatalf("unexpected compact event: %+v", compactDiag)
	}

	logText := debugLog.String()
	if logText == "" {
		t.Fatal("expected redacted debug log output")
	}
	for _, leaked := range []string{secret, promptSecret, fileBody} {
		if strings.Contains(logText, leaked) {
			t.Fatalf("debug log leaked %q:\n%s", leaked, logText)
		}
	}
	if !strings.Contains(logText, `"request_id"`) || !strings.Contains(logText, `"provider_error_class":"server"`) ||
		!strings.Contains(logText, `"approval_source":"user"`) || !strings.Contains(logText, `"truncation_reason":"tool_output_limit"`) {
		t.Fatalf("debug log missing structured fields:\n%s", logText)
	}
	for _, line := range strings.Split(strings.TrimSpace(logText), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("debug log line is not JSON: %q: %v", line, err)
		}
		if _, ok := rec["delta"]; ok {
			t.Fatalf("debug log must not include streamed content: %s", line)
		}
		if _, ok := rec["output"]; ok {
			t.Fatalf("debug log must not include tool output: %s", line)
		}
	}
}

func TestCompactionDiagnosticFields(t *testing.T) {
	comp := &fakeCompactor{}
	ctxMgr := NewContextManager(ContextConfig{
		CompactThreshold: 0.80,
		MaxContextTokens: 2000,
		CompactModel:     "compact-model",
		Completer:        comp,
	})
	var calls int
	prov := &scriptedProvider{fn: func(context.Context, int, provider.ChatRequest) ([]provider.StreamEvent, error) {
		calls++
		return []provider.StreamEvent{
			{Type: provider.EventTextDelta, Delta: "reply"},
			{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 1750, OutputTokens: 100}},
			{Type: provider.EventDone},
		}, nil
	}}
	var debugLog bytes.Buffer
	ag := New(Config{
		Provider:         prov,
		ContextManager:   ctxMgr,
		ActiveModel:      "main-model",
		MaxContextTokens: 2000,
		AppConfig:        config.Config{CompactModel: "compact-model", ContextWindow: 2000},
		DebugLog:         &debugLog,
	})
	var compact *Event
	for i := 0; i < 4 && compact == nil; i++ {
		if _, err := ag.Run(context.Background(), "turn", func(ev Event) {
			if ev.Type == EventCompact {
				cp := ev
				compact = &cp
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if compact == nil {
		t.Fatal("expected compaction event")
	}
	if compact.RequestID == "" || compact.Generation == 0 || compact.EstimatedTokens <= 0 ||
		compact.TruncationReason != "auto_compaction" || compact.Duration <= 0 {
		t.Fatalf("compaction diagnostic fields incomplete: %+v", compact)
	}
	if !strings.Contains(debugLog.String(), `"truncation_reason":"auto_compaction"`) {
		t.Fatalf("compaction missing from debug log: %s", debugLog.String())
	}
}
