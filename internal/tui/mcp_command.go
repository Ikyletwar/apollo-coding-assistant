package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

func cmdMCP(ctx context.Context, m *Model, rest string) (SlashActionOutcome, error) {
	args := strings.Fields(rest)
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		names := make([]string, 0, len(m.opts.Config.MCPServers))
		for n := range m.opts.Config.MCPServers {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			return SlashActionOutcome{Handled: true, Notice: `No MCP servers configured. Add an "mcp_servers" object to config.json.`}, nil
		}
		var b strings.Builder
		for _, n := range names {
			s := m.opts.Config.MCPServers[n]
			typ := s.Type
			if typ == "" {
				typ = "stdio"
			}
			status := "enabled"
			if s.Disabled {
				status = "disabled"
			}
			fmt.Fprintf(&b, "%s | %s | %s\n", n, typ, status)
		}
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}
	if strings.EqualFold(args[0], "tools") {
		if m.opts.MCPClient == nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "MCP client is unavailable."}, nil
		}
		server := ""
		if len(args) > 1 {
			server = args[1]
		}
		list, err := m.opts.MCPClient.ListTools(ctx, server)
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "MCP discovery failed: " + err.Error()}, nil
		}
		if len(list) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "No MCP tools found."}, nil
		}
		var b strings.Builder
		for _, x := range list {
			fmt.Fprintf(&b, "%s | %s | %s | %s\n", x.Server, x.Name, x.Description, string(x.StrippedSchema))
		}
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}
	return SlashActionOutcome{Handled: true, IsError: true, Notice: "Usage: /mcp [list|tools [server]]"}, nil
}
