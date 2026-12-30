package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
)

func TestMCPCommandServerListing(t *testing.T) {
	m := &Model{opts: Options{Config: config.Config{MCPServers: map[string]config.MCPServer{"local": {Type: "stdio"}, "remote": {Type: "http", Disabled: true}}}}}
	out, err := cmdMCP(context.Background(), m, "")
	if err != nil || !strings.Contains(out.Notice, "local | stdio | enabled") || !strings.Contains(out.Notice, "remote | http | disabled") {
		t.Fatalf("out=%#v err=%v", out, err)
	}
}
func TestMCPCommandEmpty(t *testing.T) {
	m := &Model{opts: Options{Config: config.Default()}}
	out, err := cmdMCP(context.Background(), m, "list")
	if err != nil || !strings.Contains(out.Notice, "mcp_servers") {
		t.Fatalf("out=%#v err=%v", out, err)
	}
}
