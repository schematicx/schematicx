package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
)

// protocolVersion is the MCP revision this client speaks.
const protocolVersion = "2025-06-18"

// Client is connected to MCP servers and lists and calls only their allowed tools.
type Client struct {
	servers []connection
}

type connection struct {
	server  Server
	program *program
}

// Tool is an allowed tool of a server.
type Tool struct {
	Server      string
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Result is what a tool call answered: its content blocks as MCP sends them, and whether the tool reported an error.
type Result struct {
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"isError"`
}

// Connect starts each server's program and initializes an MCP session with it. Every server is checked before any
// is started; on an error the programs started so far are closed.
func Connect(ctx context.Context, log *slog.Logger, servers []Server) (*Client, error) {
	if err := validate(servers); err != nil {
		return nil, err
	}
	c := &Client{}
	for _, s := range servers {
		if s.URL != "" {
			return nil, errors.Join(fmt.Errorf("server %q: servers reached by URL are not supported yet", s.Name), c.Close())
		}
		p, err := startProgram(ctx, log, s)
		if err != nil {
			return nil, errors.Join(err, c.Close())
		}
		c.servers = append(c.servers, connection{server: s, program: p})
		if err := initialize(ctx, p); err != nil {
			return nil, errors.Join(fmt.Errorf("initialize server %q: %w", s.Name, err), c.Close())
		}
	}
	return c, nil
}

func initialize(ctx context.Context, p *program) error {
	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "schematicx", "version": "1"},
	}
	if _, err := p.request(ctx, "initialize", params); err != nil {
		return err
	}
	return p.notify("notifications/initialized")
}

// Tools returns the allowed tools of every server, in the servers' order. An allowed exact name a server does not
// have is an error.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var allowed []Tool
	for _, conn := range c.servers {
		tools, err := conn.list(ctx)
		if err != nil {
			return nil, err
		}
		has := map[string]bool{}
		for _, t := range tools {
			has[t.Name] = true
			if conn.server.allows(t.Name) {
				allowed = append(allowed, t)
			}
		}
		for _, name := range conn.server.Tools {
			if name != AllTools && !has[name] {
				return nil, fmt.Errorf("server %q has no tool %q", conn.server.Name, name)
			}
		}
	}
	return allowed, nil
}

// list returns all of the server's tools, following tools/list's pages.
func (conn connection) list(ctx context.Context) ([]Tool, error) {
	var tools []Tool
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := conn.program.request(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("list the tools of server %q: %w", conn.server.Name, err)
		}
		var page struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("list the tools of server %q: %w", conn.server.Name, err)
		}
		for _, t := range page.Tools {
			tools = append(tools, Tool{Server: conn.server.Name, Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
		if page.NextCursor == "" {
			return tools, nil
		}
		cursor = page.NextCursor
	}
}

// Call calls tool on server with args. A tool that is not allowed is refused before anything is sent to the server.
func (c *Client) Call(ctx context.Context, server, tool string, args json.RawMessage) (Result, error) {
	conn, ok := c.connection(server)
	if !ok {
		return Result{}, fmt.Errorf("call %q: no server %q", tool, server)
	}
	if !conn.server.allows(tool) {
		return Result{}, fmt.Errorf("server %q: tool %q is not allowed", server, tool)
	}
	tools, err := conn.list(ctx)
	if err != nil {
		return Result{}, err
	}
	if !hasTool(tools, tool) {
		return Result{}, fmt.Errorf("server %q has no tool %q", server, tool)
	}
	raw, err := conn.program.request(ctx, "tools/call", map[string]any{"name": tool, "arguments": args})
	if err != nil {
		return Result{}, fmt.Errorf("call tool %q of server %q: %w", tool, server, err)
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return Result{}, fmt.Errorf("call tool %q of server %q: %w", tool, server, err)
	}
	return result, nil
}

func hasTool(tools []Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func (c *Client) connection(server string) (connection, bool) {
	for _, conn := range c.servers {
		if conn.server.Name == server {
			return conn, true
		}
	}
	return connection{}, false
}

// Close kills each started program's process group and waits for it.
func (c *Client) Close() error {
	var errs []error
	for _, conn := range c.servers {
		if err := conn.program.close(); err != nil {
			errs = append(errs, fmt.Errorf("close server %q: %w", conn.server.Name, err))
		}
	}
	c.servers = nil
	return errors.Join(errs...)
}
