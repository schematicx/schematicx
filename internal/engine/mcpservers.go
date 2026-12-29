package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/config"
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

// stationServers are the servers of configured that station's tools name, in the order first named, each allowing the
// tools named, and why they cannot be connected to when a server is not in configured.
func stationServers(station factory.Station, configured map[string]config.MCPServer) ([]mcpclient.Server, string) {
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
		cfg, ok := configured[name]
		if !ok {
			return nil, fmt.Sprintf("station %s names the MCP server %s, which config.yaml does not have", station.Name, name)
		}
		servers = append(servers, mcpclient.Server{
			Name: name, Tools: []string{tool}, Command: cfg.Command, Env: cfg.Env, URL: cfg.URL, TokenEnv: cfg.TokenEnv,
		})
	}
	return servers, ""
}

// configuredServers are the MCP servers as r.MCPServers gives them now, nil when it is unset.
func (r *Engine) configuredServers() map[string]config.MCPServer {
	if r.MCPServers == nil {
		return nil
	}
	return r.MCPServers()
}

// connectServers connects run runID to the servers of configured that station's tools name and keeps their allowed
// tools for it, and returns why it could not, with the server named when that is a missing sign-in. A station naming
// none connects nothing.
func (r *Engine) connectServers(ctx context.Context, runID int64, station factory.Station,
	configured map[string]config.MCPServer,
) (reason, signIn string) {
	servers, reason := stationServers(station, configured)
	if reason != "" || len(servers) == 0 {
		return reason, ""
	}
	if r.ToolServers == nil {
		return fmt.Sprintf("station %s names MCP servers, but this engine cannot connect to any", station.Name), ""
	}
	// Only err.Error(): mcpclient keeps what a server said in ServerError.Detail, which may hold a secret.
	client, err := r.ToolServers.Connect(ctx, servers)
	if signInErr, ok := errors.AsType[*mcpclient.SignInNeededError](err); ok {
		return signInReason(signInErr.Server), signInErr.Server
	}
	if err != nil {
		return "Could not connect to the station's MCP servers: " + err.Error(), ""
	}
	tools, err := client.Tools(ctx)
	if err != nil {
		r.closeServers(client)
		if signInErr, ok := errors.AsType[*mcpclient.SignInNeededError](err); ok {
			return signInReason(signInErr.Server), signInErr.Server
		}
		return "Could not list the tools of the station's MCP servers: " + err.Error(), ""
	}
	rs := &runServers{client: client, tools: map[string]mcpclient.Tool{}}
	for _, s := range servers {
		rs.hidden = append(rs.hidden, configured[s.Name].AccessEnv()...)
	}
	for _, t := range tools {
		name := serverToolName(t)
		// The name joins claude's comma-separated --allowedTools, and its API takes only these names.
		if !safeToolName.MatchString(mcpToolPrefix + name) {
			r.closeServers(client)
			return fmt.Sprintf("The MCP server %s has the tool %q, whose name the agent cannot be given: only letters, "+
				"digits, _ and -, at most 64 with its prefix %s", t.Server, cutName(t.Name), mcpToolPrefix+t.Server+"__"), ""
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
	return "", ""
}

// signInReason says that server's access must be signed in to, and the command that does it.
func signInReason(server string) string {
	return fmt.Sprintf("The MCP server %s needs a sign-in: run schematicx mcp connect %s.", server, server)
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
// over answers turnEnded. A failed call is an error result holding the error and what the server said; when the
// server's access must be signed in to again, signIn names the server and the result says that the run waits for it.
// The server's secrets are hidden in any answer, and a structured-only answer is given as its JSON.
func callServerTool(ctx context.Context, rs *runServers, name string, args json.RawMessage) (result ToolResult,
	signIn string, ok bool,
) {
	if rs == nil {
		return ToolResult{}, "", false
	}
	tool, ok := rs.tools[name]
	if !ok {
		return ToolResult{}, "", false
	}
	if rs.ended.Load() {
		return turnEnded, "", true
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	secrets := secretForms(rs.hidden)
	called, err := rs.client.Call(ctx, tool.Server, tool.Name, args)
	if err != nil {
		text := err.Error()
		if serverErr, ok := errors.AsType[*mcpclient.ServerError](err); ok && serverErr.Detail != "" {
			text += ": " + serverErr.Detail
		}
		if errors.Is(err, mcpclient.ErrSignInNeeded) {
			text += ". " + signInReason(tool.Server) + " The run waits for it and goes on after it; end your turn."
			signIn = tool.Server
		}
		return ToolResult{Text: hideValues(text, secrets), IsError: true}, signIn, true
	}
	text := resultText(called.Content)
	if text == "" && len(called.StructuredContent) > 0 {
		text = string(called.StructuredContent)
	}
	return ToolResult{Text: hideValues(text, secrets), IsError: called.IsError}, "", true
}

var turnEnded = ToolResult{Text: "the turn this call came in has ended; end your turn", IsError: true}

// minHiddenLength is the shortest value hidden: shorter ones, such as the profile default, are words an answer holds.
const minHiddenLength = 8

// secretForms are the values of at least minHiddenLength characters of the variables envs, each as it is and as it is
// written inside a JSON string, longest first, so a shorter value that is part of a longer one cannot leave the rest of
// it showing. Other forms, such as \u0026 for &, are not covered.
func secretForms(envs []string) []string {
	var forms []string
	for _, value := range mcpclient.AccessValues(envs) {
		if utf8.RuneCountInString(value) < minHiddenLength {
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
