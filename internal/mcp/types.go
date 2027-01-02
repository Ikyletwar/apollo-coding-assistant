// Package mcp implements a token-efficient Model Context Protocol (MCP) client
// supporting stdio and HTTP transports with lazy connection/loading and
// stripped JSON schemas.
package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Transport identifies how Apollo communicates with an MCP server.
type Transport string

const (
	TransportStdio Transport = "stdio"
	TransportHTTP  Transport = "http"
)

// ServerConfig defines a single external MCP server. Nothing is spawned or
// dialed until on-demand discovery or tool execution is requested.
type ServerConfig struct {
	Name              string            `json:"name"`
	Transport         Transport         `json:"transport"`
	Command           string            `json:"command,omitempty"`             // stdio: executable path or name
	Args              []string          `json:"args,omitempty"`                // stdio: command arguments
	Env               map[string]string `json:"env,omitempty"`                 // stdio: explicit extra environment variables
	PassEnv           []string          `json:"pass_env,omitempty"`            // stdio: extra parent variables to forward (still scrubbed)
	Dir               string            `json:"dir,omitempty"`                 // stdio: optional working directory
	URL               string            `json:"url,omitempty"`                 // http: MCP endpoint URL
	Headers           map[string]string `json:"headers,omitempty"`             // http: static headers (e.g. Authorization)
	TimeoutSec        int               `json:"timeout_sec,omitempty"`         // per-call timeout (default 30s)
	ConnectTimeoutSec int               `json:"connect_timeout_sec,omitempty"` // initialize/handshake timeout (default 10s)
	Disabled          bool              `json:"disabled,omitempty"`            // skip server when true
	MaxDescLen        int               `json:"max_desc_len,omitempty"`        // stripped description cap (default 160)
	MaxTools          int               `json:"max_tools,omitempty"`           // discovered tool cap (default 128)
	MaxSchemaBytes    int               `json:"max_schema_bytes,omitempty"`    // stripped schema byte cap (default 8192)
	Trusted           bool              `json:"trusted,omitempty"`             // server tools may run without extra YOLO approval
	AllowedTools      []string          `json:"allowed_tools,omitempty"`       // trusted tool names for this server
}

func (c ServerConfig) effectiveTimeout() time.Duration {
	if c.TimeoutSec > 0 {
		return time.Duration(c.TimeoutSec) * time.Second
	}
	return 30 * time.Second
}

func (c ServerConfig) effectiveConnectTimeout() time.Duration {
	if c.ConnectTimeoutSec > 0 {
		return time.Duration(c.ConnectTimeoutSec) * time.Second
	}
	if c.TimeoutSec > 0 && time.Duration(c.TimeoutSec)*time.Second < 10*time.Second {
		return time.Duration(c.TimeoutSec) * time.Second
	}
	return 10 * time.Second
}

func (c ServerConfig) effectiveMaxDesc() int {
	if c.MaxDescLen > 0 {
		return c.MaxDescLen
	}
	return 160
}
func (c ServerConfig) effectiveMaxTools() int {
	if c.MaxTools > 0 {
		return c.MaxTools
	}
	return 128
}
func (c ServerConfig) effectiveMaxSchemaBytes() int {
	if c.MaxSchemaBytes > 0 {
		return c.MaxSchemaBytes
	}
	return 8 * 1024
}

func (c ServerConfig) toolTrusted(toolName string) bool {
	if c.Trusted {
		return true
	}
	for _, allowed := range c.AllowedTools {
		if strings.TrimSpace(allowed) == toolName {
			return true
		}
	}
	return false
}

// ToolSummary holds token-lean metadata and a stripped parameter schema for an
// MCP tool. Full schema parsing is deferred until execution or explicit load.
// Trusted is true for operator-approved servers/tools; ReadOnly reflects an
// explicit MCP readOnlyHint annotation. Unknown tools default to untrusted and
// side-effecting.
type ToolSummary struct {
	Server         string          `json:"server"`
	Name           string          `json:"name"`
	QualifiedName  string          `json:"qualified_name"` // e.g. "mcp__<server>__<tool>"
	Description    string          `json:"description"`
	StrippedSchema json.RawMessage `json:"stripped_schema"`
	Trusted        bool            `json:"trusted,omitempty"`
	ReadOnly       bool            `json:"read_only,omitempty"`
}

// CallResult represents normalized output returned by an MCP tool call.
type CallResult struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// Client abstracts lazy discovery and execution across configured MCP servers.
type Client interface {
	// ListTools lazily initializes/discovers tools from all enabled servers (or a
	// single server if serverName is non-empty) using stripped schemas.
	ListTools(ctx context.Context, serverName string) ([]ToolSummary, error)

	// CallTool lazily connects to the target server if needed and executes toolName.
	CallTool(ctx context.Context, serverName, toolName string, arguments json.RawMessage) (CallResult, error)

	// Close terminates all active stdio subprocesses and releases resources.
	Close() error
}
