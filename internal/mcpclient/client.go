package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// protocolVersion is the MCP revision this client speaks.
const protocolVersion = "2025-06-18"

// ErrServerStopped is the error of a request to a program that exited, closed its output or was ended.
var ErrServerStopped = errors.New("the server stopped")

// ErrClosed is the error of a request under way when the client closed, or made after it.
var ErrClosed = errors.New("the client closed")

// errTimedOut is the cause of a context ended by a server's own time limit rather than by the caller. It wraps
// context.DeadlineExceeded because net/http reports a context's cause instead of its error.
var errTimedOut = fmt.Errorf("the server's time limit ran out: %w", context.DeadlineExceeded)

func withLimit(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, limit, errTimedOut)
}

// Client is connected to MCP servers and lists and calls only their allowed tools.
type Client struct {
	// servers is set by Connect and never changed after it, so calls may read it while Close runs.
	servers   []connection
	closeOnce sync.Once
}

type connection struct {
	server    Server
	transport transport
}

// messenger carries JSON-RPC messages within one session with a server.
type messenger interface {
	request(ctx context.Context, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string) error
}

// transport carries JSON-RPC messages to one server, either a started program or a URL.
type transport interface {
	messenger
	// initialize starts the MCP session that later messages are sent in.
	initialize(ctx context.Context) error
	// bearers are the tokens sent to the server so far, which a server may echo back.
	bearers() []string
	close() error
}

// Tool is an allowed tool of a server.
type Tool struct {
	Server      string
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Result is what a tool call answered, as MCP sends it: its content blocks, its structured content and _meta when the
// server sent them, and whether the tool reported an error.
type Result struct {
	Content           json.RawMessage `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError"`
	Meta              json.RawMessage `json:"_meta,omitempty"`
}

// Connect starts each server's program or reaches it at its URL, initializes an MCP session with it and lists its
// tools, all within the server's connect limit. Every server, and the token of each reached by URL, is checked before
// any is started; on an error the programs started so far are closed. No server may name GitHub's token variables or
// one of hidden, such as the identities' token_env, as its TokenEnv or in its Env: only the gateway reads those.
func Connect(ctx context.Context, log *slog.Logger, servers []Server, hidden ...string) (*Client, error) {
	if err := validate(servers, slices.Concat(gitHubTokenEnvs, hidden)); err != nil {
		return nil, err
	}
	servers = slices.Clone(servers)
	for i := range servers {
		servers[i] = servers[i].clone()
	}
	remotes := map[string]*remote{}
	for _, s := range servers {
		if s.URL != "" {
			r, err := newRemote(log, s)
			if err != nil {
				return nil, err
			}
			remotes[s.Name] = r
		}
	}
	c := &Client{}
	for _, s := range servers {
		var t transport
		if r, ok := remotes[s.Name]; ok {
			t = r
		} else {
			p, err := startProgram(ctx, log, s)
			if err != nil {
				return nil, errors.Join(err, c.Close())
			}
			t = p
		}
		conn := connection{server: s, transport: t}
		c.servers = append(c.servers, conn)
		if err := conn.connect(ctx); err != nil {
			return nil, errors.Join(err, c.Close())
		}
	}
	return c, nil
}

func (conn connection) connect(ctx context.Context) error {
	ctx, cancel := withLimit(ctx, conn.server.connectTimeout())
	defer cancel()
	if err := conn.transport.initialize(ctx); err != nil {
		return fmt.Errorf("initialize server %q: %w", conn.server.Name, err)
	}
	_, err := conn.list(ctx)
	return err
}

// handshake initializes an MCP session through m.
func handshake(ctx context.Context, m messenger) error {
	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "schematicx", "version": "1"},
	}
	raw, err := m.request(ctx, "initialize", params)
	if err != nil {
		return err
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("initialize: %w", malformed("the answer is not an initialize result", err))
	}
	if result.ProtocolVersion != protocolVersion {
		return fmt.Errorf("initialize: %w", serverError(
			fmt.Sprintf("the server speaks another MCP version than %q", protocolVersion), result.ProtocolVersion))
	}
	return m.notify(ctx, "notifications/initialized")
}

// Tools returns the allowed tools of every server, in the servers' order, each server's listing within its call
// limit. An allowed exact name a server does not have is an error. A tool whose name holds a bearer token sent to its
// server is left out, also when allowed by that name, and those tokens are hidden in the other tools' descriptions and
// input schemas, keys included.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var allowed []Tool
	for _, conn := range c.servers {
		tools, err := conn.limitedList(ctx)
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
		bearers := conn.transport.bearers()
		for _, name := range conn.server.Tools {
			if name != AllTools && !has[name] && Hide(name, bearers...) == name {
				return nil, fmt.Errorf("server %q has no tool %q", conn.server.Name, name)
			}
		}
	}
	return allowed, nil
}

func (conn connection) limitedList(ctx context.Context) ([]Tool, error) {
	ctx, cancel := withLimit(ctx, conn.server.callTimeout())
	defer cancel()
	return conn.list(ctx)
}

// list returns all of the server's tools, following tools/list's pages, without a tool whose name holds a bearer token
// sent so far, and with those tokens hidden in each one's description and input schema.
func (conn connection) list(ctx context.Context) ([]Tool, error) {
	var tools []Tool
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := conn.transport.request(ctx, "tools/list", params)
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
			return nil, fmt.Errorf("list the tools of server %q: %w", conn.server.Name, malformed("the answer is not a tool list", err))
		}
		for _, t := range page.Tools {
			tools = append(tools, Tool{Server: conn.server.Name, Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
		if page.NextCursor == "" {
			return hideInTools(tools, conn.transport.bearers()), nil
		}
		cursor = page.NextCursor
	}
}

// Call calls tool on server with args within the server's call limit. A tool that is not allowed is refused before
// anything is sent to the server, and a tool Tools does not give, such as one whose name holds a bearer token, is
// refused before it is called. The bearer tokens sent to the server, also renewed ones, are hidden in the result and
// in the error's ServerError Detail.
func (c *Client) Call(ctx context.Context, server, tool string, args json.RawMessage) (Result, error) {
	conn, ok := c.connection(server)
	if !ok {
		return Result{}, fmt.Errorf("call %q: no server %q", tool, server)
	}
	if !conn.server.allows(tool) {
		return Result{}, fmt.Errorf("server %q: tool %q is not allowed", server, tool)
	}
	ctx, cancel := withLimit(ctx, conn.server.callTimeout())
	defer cancel()
	tools, err := conn.list(ctx)
	if err != nil {
		hideInError(err, conn.transport.bearers())
		return Result{}, fmt.Errorf("call tool %q: %w", tool, err)
	}
	if !hasTool(tools, tool) {
		return Result{}, fmt.Errorf("server %q has no tool %q", server, tool)
	}
	raw, err := conn.transport.request(ctx, "tools/call", map[string]any{"name": tool, "arguments": args})
	bearers := conn.transport.bearers()
	if err != nil {
		hideInError(err, bearers)
		return Result{}, fmt.Errorf("call tool %q of server %q: %w", tool, server, err)
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return Result{}, fmt.Errorf("call tool %q of server %q: %w", tool, server, malformed("the answer is not a tool result", err))
	}
	return hideInResult(result, bearers), nil
}

func hideInTools(tools []Tool, values []string) []Tool {
	if len(values) == 0 {
		return tools
	}
	kept := tools[:0]
	for _, t := range tools {
		// A hidden name could not be called, and the agent's tool names take no brackets: such a tool is left out.
		if Hide(t.Name, values...) != t.Name {
			continue
		}
		t.Description = Hide(t.Description, values...)
		t.InputSchema = hideInJSON(t.InputSchema, values, false)
		kept = append(kept, t)
	}
	return kept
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

// Close kills each started program's process group and waits for it, and cancels the requests to the URLs. Calls
// under way and calls made later fail with ErrClosed. Close may run while calls do; a second Close does nothing.
func (c *Client) Close() error {
	var errs []error
	c.closeOnce.Do(func() {
		for _, conn := range c.servers {
			if err := conn.transport.close(); err != nil {
				errs = append(errs, fmt.Errorf("close server %q: %w", conn.server.Name, err))
			}
		}
	})
	return errors.Join(errs...)
}
