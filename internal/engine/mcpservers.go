package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

// ToolServers connects to the MCP servers other than the factory's that a station's tools name. It holds their access,
// so the agent never has it: their tools reach the agent only through the factory's MCP endpoint.
type ToolServers interface {
	// Connect starts or reaches each server and returns a client of their allowed tools, which the caller closes.
	Connect(ctx context.Context, servers []mcpclient.Server) (ToolClient, error)
}

// ToolClient is connected to MCP servers and lists and calls only their allowed tools, as mcpclient.Client does.
type ToolClient interface {
	Tools(ctx context.Context) ([]mcpclient.Tool, error)
	Call(ctx context.Context, server, tool string, args json.RawMessage) (mcpclient.Result, error)
	Close() error
}

// safeToolName is a tool name Claude's API takes.
var safeToolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// hiddenValue replaces the value of a server's env or token_env variable in what a server said.
const hiddenValue = "[hidden]"

// runServers are the MCP servers one run is connected to and their allowed tools, by the name the agent knows them by.
type runServers struct {
	client ToolClient
	tools  map[string]mcpclient.Tool
	order  []string
	// hidden names the variables whose values never reach the agent through what a server said.
	hidden []string
}

// serverToolName is the name the agent knows a server's tool by: <server>__<tool>, as a server's name holds no _.
func serverToolName(t mcpclient.Tool) string {
	return t.Server + "__" + t.Name
}

// stationServers are the servers station's tools name, in the order first named, each allowing the tools named, and
// why they cannot be connected to when a server is not in MCPServers.
func (r *Engine) stationServers(station factory.Station) ([]mcpclient.Server, string) {
	var servers []mcpclient.Server
	for _, t := range station.Tools {
		name, tool, ok := t.MCPServer()
		if !ok {
			continue
		}
		if tool == "*" {
			tool = mcpclient.AllTools
		}
		i := slices.IndexFunc(servers, func(s mcpclient.Server) bool { return s.Name == name })
		if i >= 0 {
			servers[i].Tools = append(servers[i].Tools, tool)
			continue
		}
		cfg, ok := r.MCPServers[name]
		if !ok {
			return nil, fmt.Sprintf("station %s names the MCP server %s, which config.yaml does not have", station.Name, name)
		}
		servers = append(servers, mcpclient.Server{
			Name: name, Tools: []string{tool}, Command: cfg.Command, Env: cfg.Env, URL: cfg.URL, TokenEnv: cfg.TokenEnv,
		})
	}
	return servers, ""
}

// connectServers connects run runID to the servers station's tools name and keeps their allowed tools for it, and
// returns why it could not. A station naming none connects nothing.
func (r *Engine) connectServers(ctx context.Context, runID int64, station factory.Station) string {
	servers, reason := r.stationServers(station)
	if reason != "" || len(servers) == 0 {
		return reason
	}
	if r.ToolServers == nil {
		return fmt.Sprintf("station %s names MCP servers, but this engine cannot connect to any", station.Name)
	}
	// Only err.Error(): mcpclient keeps what a server said in ServerError.Detail, which may hold a secret.
	client, err := r.ToolServers.Connect(ctx, servers)
	if err != nil {
		return "Could not connect to the station's MCP servers: " + err.Error()
	}
	tools, err := client.Tools(ctx)
	if err != nil {
		r.closeServers(client)
		return "Could not list the tools of the station's MCP servers: " + err.Error()
	}
	rs := &runServers{client: client, tools: map[string]mcpclient.Tool{}}
	for _, t := range tools {
		name := serverToolName(t)
		// The name joins claude's comma-separated --allowedTools, and its API takes only these names.
		if !safeToolName.MatchString(mcpToolPrefix + name) {
			r.closeServers(client)
			return fmt.Sprintf("The MCP server %s has the tool %q, whose name the agent cannot be given: only letters, "+
				"digits, _ and -, at most 64 with its prefix %s", t.Server, cutName(t.Name), mcpToolPrefix+t.Server+"__")
		}
		rs.tools[name] = t
		rs.order = append(rs.order, name)
	}
	for _, s := range servers {
		rs.hidden = append(rs.hidden, r.MCPServers[s.Name].AccessEnv()...)
	}
	r.mu.Lock()
	if r.servers == nil {
		r.servers = map[int64]*runServers{}
	}
	r.servers[runID] = rs
	r.mu.Unlock()
	return ""
}

// maxNameInReason is how much of a server's own tool name a failure reason quotes.
const maxNameInReason = 40

// cutName is name cut to maxNameInReason characters, with … when it was longer.
func cutName(name string) string {
	if r := []rune(name); len(r) > maxNameInReason {
		return string(r[:maxNameInReason]) + "…"
	}
	return name
}

// releaseServers forgets run runID's servers and closes them, which ends the programs it started.
func (r *Engine) releaseServers(runID int64) {
	r.mu.Lock()
	rs, ok := r.servers[runID]
	delete(r.servers, runID)
	r.mu.Unlock()
	if ok {
		r.closeServers(rs.client)
	}
}

func (r *Engine) closeServers(client ToolClient) {
	if err := client.Close(); err != nil {
		r.Logger.Warn("close a run's MCP servers", "err", err)
	}
}

func (r *Engine) runServers(runID int64) (*runServers, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rs, ok := r.servers[runID]
	return rs, ok
}

// serverTools are run runID's allowed server tools in the servers' order, nil when it is connected to none.
func (r *Engine) serverTools(runID int64) []mcpclient.Tool {
	rs, ok := r.runServers(runID)
	if !ok {
		return nil
	}
	tools := make([]mcpclient.Tool, 0, len(rs.order))
	for _, name := range rs.order {
		tools = append(tools, rs.tools[name])
	}
	return tools
}

// hiddenEnvs are the variables no agent's program gets: the identities' tokens and every MCP server's access.
func (r *Engine) hiddenEnvs() []string {
	envs := slices.Clone(r.TokenEnvs)
	for _, s := range r.MCPServers {
		envs = append(envs, s.AccessEnv()...)
	}
	return envs
}

// callServerTool calls the run's server tool the agent knows as name, and false when the run has no such tool. A
// failed call is an error result holding the error and what the server said. The server's secrets are hidden in any
// answer, and a structured-only answer is given as its JSON.
func (r *Engine) callServerTool(ctx context.Context, runID int64, name string, args json.RawMessage) (ToolResult,
	bool,
) {
	rs, ok := r.runServers(runID)
	if !ok {
		return ToolResult{}, false
	}
	tool, ok := rs.tools[name]
	if !ok {
		return ToolResult{}, false
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	secrets := secretValues(rs.hidden)
	result, err := rs.client.Call(ctx, tool.Server, tool.Name, args)
	if err != nil {
		text := err.Error()
		if serverErr, ok := errors.AsType[*mcpclient.ServerError](err); ok && serverErr.Detail != "" {
			text += ": " + hideValues(serverErr.Detail, secrets)
		}
		return ToolResult{Text: text, IsError: true}, true
	}
	text := resultText(result.Content, secrets)
	if text == "" && len(result.StructuredContent) > 0 {
		text = hideInJSON(result.StructuredContent, secrets)
	}
	return ToolResult{Text: hideValues(text, secrets), IsError: result.IsError}, true
}

// secretValues are the set values of the variables envs, longest first, so a shorter value that is part of a longer
// one cannot leave the rest of it showing.
func secretValues(envs []string) []string {
	var values []string
	for _, name := range envs {
		if value := os.Getenv(name); value != "" {
			values = append(values, value)
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	return values
}

// hideValues replaces each of secrets in text with hiddenValue.
func hideValues(text string, secrets []string) string {
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, hiddenValue)
	}
	return text
}

// hideInJSON is data as JSON with secrets hidden in its decoded strings and keys, which an encoder may have escaped
// out of reach of a plain replace; data that is no JSON is hidden as text.
func hideInJSON(data json.RawMessage, secrets []string) string {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return hideValues(string(data), secrets)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(hideInValue(v, secrets)); err != nil {
		return hideValues(string(data), secrets)
	}
	return hideValues(strings.TrimSuffix(out.String(), "\n"), secrets)
}

func hideInValue(v any, secrets []string) any {
	switch v := v.(type) {
	case string:
		return hideValues(v, secrets)
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = hideInValue(e, secrets)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[hideValues(k, secrets)] = hideInValue(e, secrets)
		}
		return out
	default:
		return v
	}
}

// resultText is a tool result's content as one text with secrets hidden: each text block's text, and each other
// block as its JSON.
func resultText(content json.RawMessage, secrets []string) string {
	var blocks []json.RawMessage
	if err := json.Unmarshal(content, &blocks); err != nil {
		return hideInJSON(content, secrets)
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &block) == nil && block.Type == "text" {
			parts = append(parts, block.Text)
			continue
		}
		parts = append(parts, hideInJSON(b, secrets))
	}
	return strings.Join(parts, "\n")
}
