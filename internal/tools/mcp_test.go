package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/apollo-cli/apollo/internal/mcp"
)

type fakeMCP struct{ calls int }

func (f *fakeMCP) ListTools(context.Context, string) ([]mcp.ToolSummary, error) {
	return []mcp.ToolSummary{{Server: "s", Name: "t", Description: "d", StrippedSchema: json.RawMessage(`{}`)}}, nil
}
func (f *fakeMCP) CallTool(context.Context, string, string, json.RawMessage) (mcp.CallResult, error) {
	f.calls++
	return mcp.CallResult{Content: "ok"}, nil
}
func (f *fakeMCP) Close() error { return nil }
func TestMCPToolPermissionsAndList(t *testing.T) {
	f := &fakeMCP{}
	tool := NewMCPTool(f)
	got, err := tool.Execute(context.Background(), NewSessionContext("", 0, ModePlan, nil, nil), json.RawMessage(`{"action":"call_tool","server":"s","tool":"t"}`))
	if err != nil || !got.IsError || f.calls != 0 {
		t.Fatalf("plan mode: %#v %v calls=%d", got, err, f.calls)
	}
	got, err = tool.Execute(context.Background(), NewSessionContext("", 0, ModeYOLO, nil, nil), json.RawMessage(`{"action":"call_tool","server":"s","tool":"t"}`))
	if err != nil || got.Output != "ok" || f.calls != 1 {
		t.Fatalf("yolo: %#v %v", got, err)
	}
	got, err = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"list_tools"}`))
	if err != nil || got.Output == "" {
		t.Fatalf("list: %#v %v", got, err)
	}
}
