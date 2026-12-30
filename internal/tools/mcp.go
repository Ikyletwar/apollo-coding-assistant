package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/provider"
)

type MCPTool struct{ client mcp.Client }

func NewMCPTool(client mcp.Client) *MCPTool { return &MCPTool{client: client} }

func (t *MCPTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{Name: "mcp", Description: "Discover and call tools on configured MCP servers.", Parameters: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["list_tools","call_tool"]},"server":{"type":"string"},"tool":{"type":"string"},"arguments":{"type":"object"}},"required":["action"]}`)}
}

type mcpToolArgs struct {
	Action    string          `json:"action"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func (t *MCPTool) Execute(ctx context.Context, sess *SessionContext, raw json.RawMessage) (ExecResult, error) {
	var a mcpToolArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return ExecResult{IsError: true, Output: "invalid MCP arguments: " + err.Error()}, nil
	}
	if t.client == nil {
		return ExecResult{IsError: true, Output: "MCP client unavailable"}, nil
	}
	switch a.Action {
	case "list_tools":
		list, err := t.client.ListTools(ctx, a.Server)
		if err != nil {
			return ExecResult{IsError: true, Output: err.Error()}, nil
		}
		var b strings.Builder
		for _, x := range list {
			fmt.Fprintf(&b, "%s | %s | %s | %s\n", x.Server, x.Name, x.Description, string(x.StrippedSchema))
		}
		return ExecResult{Output: strings.TrimSpace(b.String()), Summary: fmt.Sprintf("Listed %d MCP tools", len(list))}, nil
	case "call_tool":
		if sess != nil && sess.getMode() == ModePlan {
			return ExecResult{IsError: true, Output: "MCP calls are blocked in plan mode"}, nil
		}
		if sess == nil || (sess.getMode() != ModeYOLO && sess.getMode() != ModeAdmin) {
			if sess == nil || sess.Approve == nil {
				return ExecResult{IsError: true, Output: "MCP call denied: approval unavailable"}, nil
			}
			ok, err := sess.Approve(ctx, ApprovalRequest{Mode: sess.getMode(), ToolName: "mcp", Summary: fmt.Sprintf("Call MCP tool %s on server %s", a.Tool, a.Server)})
			if err != nil {
				return ExecResult{IsError: true, Output: err.Error()}, nil
			}
			if !ok {
				return ExecResult{IsError: true, Output: "MCP call denied"}, nil
			}
		}
		if len(a.Arguments) == 0 {
			a.Arguments = json.RawMessage(`{}`)
		}
		r, err := t.client.CallTool(ctx, a.Server, a.Tool, a.Arguments)
		if err != nil {
			return ExecResult{IsError: true, Output: err.Error()}, nil
		}
		return ExecResult{Output: r.Content, IsError: r.IsError, Summary: "Called MCP tool " + a.Tool}, nil
	default:
		return ExecResult{IsError: true, Output: "action must be list_tools or call_tool"}, nil
	}
}
