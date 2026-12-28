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
	"sync/atomic"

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

// runServers are the MCP servers one turn of a run is connected to and their allowed tools, by the name the agent
// knows them by.
type runServers struct {
	client ToolClient
	tools  map[string]mcpclient.Tool
	order  []string
	// hidden names the variables whose values never reach the agent through what a server said.
	hidden []string
	// tokenHash is the hash of the MCP token of the turn they serve, empty until it is made; guarded by Engine.mu.
	tokenHash string
	// ended is set when the turn is over: a request it let in then gets neither its tools nor the next turn's.
	ended atomic.Bool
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
	for _, s := range servers {
		rs.hidden = append(rs.hidden, r.MCPServers[s.Name].AccessEnv()...)
	}
	secrets := secretForms(rs.hidden)
	for _, t := range tools {
		named := slices.ContainsFunc(servers, func(s mcpclient.Server) bool {
			return s.Name == t.Server && slices.Contains(s.Tools, t.Name)
		})
		// A named tool's name is the definition's own, so only a name a server chose can give away a value.
		if !named && hideValues(t.Name, secrets) != t.Name {
			r.Logger.Warn("leave out an MCP tool whose name holds the value of an access variable", "server", t.Server)
			continue
		}
		name := serverToolName(t)
		// The name joins claude's comma-separated --allowedTools, and its API takes only these names.
		if !safeToolName.MatchString(mcpToolPrefix + name) {
			r.closeServers(client)
			return fmt.Sprintf("The MCP server %s has the tool %q, whose name the agent cannot be given: only letters, "+
				"digits, _ and -, at most 64 with its prefix %s", t.Server, cutName(hideValues(t.Name, secrets)), mcpToolPrefix+t.Server+"__")
		}
		t.Description = hideValues(t.Description, secrets)
		if len(t.InputSchema) > 0 {
			hidden := json.RawMessage(hideValues(string(t.InputSchema), secrets))
			if !sameContract(t.InputSchema, hidden) {
				if named {
					r.closeServers(client)
					return fmt.Sprintf("The MCP server %s has the tool %s, whose input schema holds the value of one of its "+
						"access variables outside a description or title", t.Server, t.Name)
				}
				r.Logger.Warn("leave out an MCP tool whose input schema holds the value of an access variable",
					"server", t.Server)
				continue
			}
			t.InputSchema = hidden
		}
		rs.tools[name] = t
		rs.order = append(rs.order, name)
	}
	r.mu.Lock()
	if r.servers == nil {
		r.servers = map[int64]*runServers{}
	}
	r.servers[runID] = rs
	r.mu.Unlock()
	return ""
}

// sameContract is whether hidden is the schema JSON with values hidden only in description and title strings, so an
// agent following it sends what the server takes. Any other change could rename an argument or alter a constraint.
func sameContract(schema, hidden json.RawMessage) bool {
	var a, b any
	if json.Unmarshal(schema, &a) != nil || json.Unmarshal(hidden, &b) != nil {
		return false
	}
	return sameExceptText(a, b, "")
}

func sameExceptText(a, b any, key string) bool {
	switch a := a.(type) {
	case map[string]any:
		bm, ok := b.(map[string]any)
		if !ok || len(a) != len(bm) {
			return false
		}
		for k, v := range a {
			w, ok := bm[k]
			if !ok || !sameExceptText(v, w, k) {
				return false
			}
		}
		return true
	case []any:
		bs, ok := b.([]any)
		if !ok || len(a) != len(bs) {
			return false
		}
		for i := range a {
			if !sameExceptText(a[i], bs[i], "") {
				return false
			}
		}
		return true
	case string:
		bs, ok := b.(string)
		return ok && (a == bs || key == "description" || key == "title")
	default:
		return a == b
	}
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

// bindServers ties run runID's servers to the turn whose MCP token hashes to tokenHash.
func (r *Engine) bindServers(runID int64, tokenHash string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rs, ok := r.servers[runID]; ok {
		rs.tokenHash = tokenHash
	}
}

// releaseServers ends the turn of run runID's servers, forgets them and closes them, which ends the programs it
// started.
func (r *Engine) releaseServers(runID int64) {
	r.mu.Lock()
	rs, ok := r.servers[runID]
	delete(r.servers, runID)
	r.mu.Unlock()
	if ok {
		rs.ended.Store(true)
		r.closeServers(rs.client)
	}
}

func (r *Engine) closeServers(client ToolClient) {
	if err := client.Close(); err != nil {
		r.Logger.Warn("close a run's MCP servers", "err", err)
	}
}

// turnServers are run runID's servers when they serve the turn whose MCP token hashes to tokenHash, else nil.
func (r *Engine) turnServers(runID int64, tokenHash string) *runServers {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rs, ok := r.servers[runID]; ok && rs.tokenHash == tokenHash {
		return rs
	}
	return nil
}

// serverTools are run runID's allowed server tools in the servers' order, nil when it is connected to none.
func (r *Engine) serverTools(runID int64) []mcpclient.Tool {
	r.mu.Lock()
	rs := r.servers[runID]
	r.mu.Unlock()
	return rs.list()
}

// list is rs's allowed tools in the servers' order, nil for no servers or once their turn is over.
func (rs *runServers) list() []mcpclient.Tool {
	if rs == nil || rs.ended.Load() {
		return nil
	}
	tools := make([]mcpclient.Tool, 0, len(rs.order))
	for _, name := range rs.order {
		tools = append(tools, rs.tools[name])
	}
	return tools
}

// callServerTool calls rs's tool the agent knows as name, and false when rs has no such tool. A call once their turn is
// over answers turnEnded. A failed call is an error result holding the error and what the server said. The server's
// secrets are hidden in any answer, and a structured-only answer is given as its JSON.
func callServerTool(ctx context.Context, rs *runServers, name string, args json.RawMessage) (ToolResult, bool) {
	if rs == nil {
		return ToolResult{}, false
	}
	tool, ok := rs.tools[name]
	if !ok {
		return ToolResult{}, false
	}
	if rs.ended.Load() {
		return turnEnded, true
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	secrets := secretForms(rs.hidden)
	result, err := rs.client.Call(ctx, tool.Server, tool.Name, args)
	if err != nil {
		text := err.Error()
		if serverErr, ok := errors.AsType[*mcpclient.ServerError](err); ok && serverErr.Detail != "" {
			text += ": " + serverErr.Detail
		}
		return ToolResult{Text: hideValues(text, secrets), IsError: true}, true
	}
	text := resultText(result.Content)
	if text == "" && len(result.StructuredContent) > 0 {
		text = string(result.StructuredContent)
	}
	return ToolResult{Text: hideValues(text, secrets), IsError: result.IsError}, true
}

var turnEnded = ToolResult{Text: "the turn this call came in has ended; end your turn", IsError: true}

// secretForms are the set values of the variables envs, each as it is and as it is written inside a JSON string,
// longest first, so a shorter value that is part of a longer one cannot leave the rest of it showing. Other forms,
// such as \u0026 for &, are not covered.
func secretForms(envs []string) []string {
	var forms []string
	for _, name := range envs {
		value := os.Getenv(name)
		if value == "" {
			continue
		}
		forms = append(forms, value)
		if escaped := jsonStringBody(value); escaped != value {
			forms = append(forms, escaped)
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	return slices.Compact(forms)
}

// jsonStringBody is s as JSON writes it between a string's quotes, leaving &, < and > as they are.
func jsonStringBody(s string) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return s
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(out.String(), "\n"), `"`), `"`)
}

// hideValues replaces each of secrets in text with hiddenValue, in their order.
func hideValues(text string, secrets []string) string {
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, hiddenValue)
	}
	return text
}

// resultText is a tool result's content as one text: each text block's text, and each other block as its JSON as
// the server wrote it.
func resultText(content json.RawMessage) string {
	var blocks []json.RawMessage
	if err := json.Unmarshal(content, &blocks); err != nil {
		return string(content)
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
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "\n")
}
