package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/apollo-cli/apollo/internal/mcp"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/redact"
)

type MCPTool struct{ client mcp.Client }

func NewMCPTool(client mcp.Client) *MCPTool { return &MCPTool{client: client} }

func (t *MCPTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{Name: "mcp", Description: "Discover and call tools on configured MCP servers. Untrusted side-effecting calls require explicit approval even in YOLO mode unless the server/tool is operator-trusted or marked read-only.", Parameters: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["list_tools","call_tool"]},"server":{"type":"string"},"tool":{"type":"string"},"arguments":{"type":"object"}},"required":["action"]}`)}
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
	secrets := sess.getSecretValues()
	switch a.Action {
	case "list_tools":
		list, err := t.client.ListTools(ctx, a.Server)
		if err != nil {
			return ExecResult{IsError: true, Output: redact.Text(err.Error(), secrets)}, nil
		}
		var b strings.Builder
		for _, x := range list {
			fmt.Fprintf(&b, "%s | %s | trusted=%t | read_only=%t | %s | %s\n", x.Server, x.Name, x.Trusted, x.ReadOnly, x.Description, string(x.StrippedSchema))
		}
		out := LimitToolOutput(redact.Text(strings.TrimSpace(b.String()), secrets), DefaultToolOutputTokenLimit)
		return ExecResult{Output: out, Summary: fmt.Sprintf("Listed %d MCP tools", len(list))}, nil
	case "call_tool":
		if sess != nil && sess.getMode() == ModePlan {
			return ExecResult{IsError: true, Output: "MCP calls are blocked in plan mode"}, nil
		}
		if len(a.Arguments) == 0 {
			a.Arguments = json.RawMessage(`{}`)
		}
		mode := sess.getMode()
		summary, found := t.lookupToolSummary(ctx, a.Server, a.Tool)
		needsApproval := true
		trustLabel := "untrusted"
		if found && summary.Trusted {
			trustLabel = "trusted"
		} else if found && summary.ReadOnly {
			trustLabel = "read-only"
		}
		switch mode {
		case ModeAdmin:
			needsApproval = false
		case ModeYOLO:
			// YOLO auto-approves only operator-trusted tools or tools that
			// explicitly declare readOnlyHint. Unknown/untrusted tools default
			// to side-effecting and still require explicit confirmation.
			needsApproval = !(found && (summary.Trusted || summary.ReadOnly))
		default:
			needsApproval = true
		}
		approvalSource := ""
		if needsApproval {
			if sess == nil || sess.Approve == nil {
				if sess != nil {
					sess.SetApprovalSource("unavailable")
				}
				return ExecResult{IsError: true, Output: "MCP call denied: approval unavailable", ApprovalSource: "unavailable"}, nil
			}
			req := ApprovalRequest{
				Mode:        mode,
				ToolName:    "mcp",
				Path:        a.Server,
				Summary:     fmt.Sprintf("Call %s MCP tool %s on server %s", trustLabel, a.Tool, a.Server),
				Preview:     fmt.Sprintf("Server: %s\nTool: %s\nArguments:\n%s", a.Server, a.Tool, boundedMCPArguments(a.Arguments, 4000)),
				Destructive: trustLabel == "untrusted",
			}
			if err := requestApproval(ctx, sess, req); err != nil {
				return ExecResult{IsError: true, Output: err.Error(), ApprovalSource: ResolveApprovalSource(sess, "user")}, nil
			}
			approvalSource = ResolveApprovalSource(sess, "user")
		} else if mode == ModeAdmin {
			approvalSource = "mode:admin"
		} else if found && summary.Trusted {
			approvalSource = "trusted"
		} else if found && summary.ReadOnly {
			approvalSource = "read_only"
		} else {
			approvalSource = DefaultApprovalSource(sess)
		}
		r, err := t.client.CallTool(ctx, a.Server, a.Tool, a.Arguments)
		if err != nil {
			return ExecResult{IsError: true, Output: redact.Text(err.Error(), secrets), ApprovalSource: approvalSource}, nil
		}
		out, truncated := LimitToolOutputWithStatus(redact.Text(r.Content, secrets), DefaultToolOutputTokenLimit)
		reason := ""
		if truncated {
			reason = "mcp_output_limit"
		}
		return ExecResult{Output: out, IsError: r.IsError, Summary: "Called MCP tool " + a.Tool, ApprovalSource: approvalSource, TruncationReason: reason}, nil
	default:
		return ExecResult{IsError: true, Output: "action must be list_tools or call_tool"}, nil
	}
}

func (t *MCPTool) lookupToolSummary(ctx context.Context, server, tool string) (mcp.ToolSummary, bool) {
	if t == nil || t.client == nil {
		return mcp.ToolSummary{}, false
	}
	list, err := t.client.ListTools(ctx, server)
	if err != nil {
		return mcp.ToolSummary{}, false
	}
	for _, sum := range list {
		if sum.Server == server && sum.Name == tool {
			return sum, true
		}
	}
	// Some clients return all servers even when a server filter is supplied.
	for _, sum := range list {
		if sum.Name == tool && (server == "" || sum.Server == server) {
			return sum, true
		}
	}
	return mcp.ToolSummary{}, false
}

func boundedMCPArguments(raw json.RawMessage, maxBytes int) string {
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return "{}"
	}
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	const marker = "\n... [arguments truncated] ..."
	if maxBytes <= len(marker) {
		cut := text[:maxBytes]
		for len(cut) > 0 && !utf8.ValidString(cut) {
			cut = cut[:len(cut)-1]
		}
		return cut
	}
	cut := text[:maxBytes-len(marker)]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + marker
}
