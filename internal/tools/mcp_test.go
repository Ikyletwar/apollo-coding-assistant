package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/provider"
)

type fakeMCP struct {
	calls       int
	tools       []mcp.ToolSummary
	callContent string
}

func (f *fakeMCP) ListTools(context.Context, string) ([]mcp.ToolSummary, error) {
	if len(f.tools) > 0 {
		return f.tools, nil
	}
	return []mcp.ToolSummary{{Server: "s", Name: "t", Description: "d", StrippedSchema: json.RawMessage(`{}`)}}, nil
}
func (f *fakeMCP) CallTool(context.Context, string, string, json.RawMessage) (mcp.CallResult, error) {
	f.calls++
	content := f.callContent
	if content == "" {
		content = "ok"
	}
	return mcp.CallResult{Content: content}, nil
}
func (f *fakeMCP) Close() error { return nil }

func TestMCPToolPermissionsApprovalAndTrust(t *testing.T) {
	callArgs := `{"action":"call_tool","server":"s","tool":"t","arguments":{"sql":"select 1"}}`
	f := &fakeMCP{}
	tool := NewMCPTool(f)

	// Plan mode blocks before any discovery or call.
	got, err := tool.Execute(context.Background(), NewSessionContext("", 0, ModePlan, nil, nil), json.RawMessage(callArgs))
	if err != nil || !got.IsError || f.calls != 0 {
		t.Fatalf("plan mode: %#v %v calls=%d", got, err, f.calls)
	}

	// YOLO still requires approval for untrusted side-effecting tools.
	got, err = tool.Execute(context.Background(), NewSessionContext("", 0, ModeYOLO, nil, nil), json.RawMessage(callArgs))
	if err != nil || !got.IsError || f.calls != 0 {
		t.Fatalf("untrusted yolo without approval should deny: %#v %v calls=%d", got, err, f.calls)
	}

	// Normal/YOLO approval must show redacted arguments.
	const secret = "sk-local-secret-argument-value"
	var captured ApprovalRequest
	promptSess := NewSessionContext("", 0, ModeYOLO, func(_ context.Context, req ApprovalRequest) (bool, error) {
		captured = req
		return true, nil
	}, nil)
	promptSess.SetSecretValues([]string{secret})
	redactedArgs := `{"action":"call_tool","server":"s","tool":"t","arguments":{"token":"` + secret + `"}}`
	got, err = tool.Execute(context.Background(), promptSess, json.RawMessage(redactedArgs))
	if err != nil || got.IsError || f.calls != 1 {
		t.Fatalf("approved untrusted call failed: %#v err=%v calls=%d", got, err, f.calls)
	}
	if !captured.Destructive || !strings.Contains(captured.Summary, "untrusted") {
		t.Fatalf("untrusted approval metadata missing: %+v", captured)
	}
	if !strings.Contains(captured.Preview, "Server: s") || !strings.Contains(captured.Preview, "Tool: t") {
		t.Fatalf("approval preview missing call context: %q", captured.Preview)
	}
	if !strings.Contains(captured.Preview, "[REDACTED]") || strings.Contains(captured.Preview, secret) {
		t.Fatalf("approval preview did not redact secret: %q", captured.Preview)
	}

	// Denied approval must not execute the tool.
	denied := &fakeMCP{}
	denyTool := NewMCPTool(denied)
	got, err = denyTool.Execute(context.Background(), NewSessionContext("", 0, ModeNormal, func(context.Context, ApprovalRequest) (bool, error) {
		return false, nil
	}, nil), json.RawMessage(callArgs))
	if err != nil || !got.IsError || denied.calls != 0 {
		t.Fatalf("denied call executed: %#v err=%v calls=%d", got, err, denied.calls)
	}

	// Trusted servers and explicit read-only tools skip YOLO approval.
	for _, summaries := range [][]mcp.ToolSummary{
		{{Server: "s", Name: "t", Trusted: true, StrippedSchema: json.RawMessage(`{}`)}},
		{{Server: "s", Name: "t", ReadOnly: true, StrippedSchema: json.RawMessage(`{}`)}},
	} {
		allowed := &fakeMCP{tools: summaries}
		allowedTool := NewMCPTool(allowed)
		got, err = allowedTool.Execute(context.Background(), NewSessionContext("", 0, ModeYOLO, nil, nil), json.RawMessage(callArgs))
		if err != nil || got.IsError || allowed.calls != 1 {
			t.Fatalf("trusted/read-only yolo tool required approval: %#v err=%v calls=%d", got, err, allowed.calls)
		}
	}

	// Admin mode is unrestricted.
	admin := &fakeMCP{}
	got, err = NewMCPTool(admin).Execute(context.Background(), NewSessionContext("", 0, ModeAdmin, nil, nil), json.RawMessage(callArgs))
	if err != nil || got.IsError || admin.calls != 1 {
		t.Fatalf("admin mcp call failed: %#v err=%v calls=%d", got, err, admin.calls)
	}

	// list_tools remains available without approval and labels trust metadata.
	list, err := tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"list_tools"}`))
	if err != nil || list.Output == "" || !strings.Contains(list.Output, "trusted=") || !strings.Contains(list.Output, "read_only=") {
		t.Fatalf("list_tools output: %#v err=%v", list, err)
	}
}

func TestMCPToolOutputBounds(t *testing.T) {
	hugeList := []mcp.ToolSummary{{
		Server:         "s",
		Name:           "t",
		Description:    strings.Repeat("日", 200000),
		StrippedSchema: json.RawMessage(`{"type":"object"}`),
	}}
	listTool := NewMCPTool(&fakeMCP{tools: hugeList})
	list, err := listTool.Execute(context.Background(), nil, json.RawMessage(`{"action":"list_tools"}`))
	if err != nil || list.IsError {
		t.Fatalf("huge list failed: %#v err=%v", list, err)
	}
	if !utf8.ValidString(list.Output) || provider.EstimateTokens(list.Output) > DefaultToolOutputTokenLimit {
		t.Fatalf("list output not bounded/valid: bytes=%d tokens=%d", len(list.Output), provider.EstimateTokens(list.Output))
	}

	hugeCall := &fakeMCP{callContent: strings.Repeat("日", 1500000)}
	callTool := NewMCPTool(hugeCall)
	got, err := callTool.Execute(context.Background(), NewSessionContext("", 0, ModeAdmin, nil, nil), json.RawMessage(`{"action":"call_tool","server":"s","tool":"t"}`))
	if err != nil || got.IsError {
		t.Fatalf("huge call failed: %#v err=%v", got, err)
	}
	if !utf8.ValidString(got.Output) || provider.EstimateTokens(got.Output) > DefaultToolOutputTokenLimit {
		t.Fatalf("call output not bounded/valid: bytes=%d tokens=%d", len(got.Output), provider.EstimateTokens(got.Output))
	}
}
