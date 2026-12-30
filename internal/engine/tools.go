package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// MCPServerName is the name claude knows the factory's MCP server by; its tools reach claude as mcp__<name>__<tool>.
const MCPServerName = factory.MCPServerName

const mcpToolPrefix = "mcp__" + MCPServerName + "__"

// deferredTools are the factory tools docs/definition.md names that this engine does not implement yet; a station
// listing one cannot run.
var deferredTools = []string{
	"open_spec_pr", "create_issue", "create_gh_issue",
	"attach_evidence", "code_health",
}

// firstDeferredTool is the first tool station lists that this engine does not implement yet.
func firstDeferredTool(station factory.Station) (string, bool) {
	for _, t := range station.Tools {
		if slices.Contains(deferredTools, t.Name) {
			return t.Name, true
		}
	}
	return "", false
}

// builtinTools are the tools station lists that claude itself provides: neither the engine's, deferred ones nor those
// of other MCP servers.
func builtinTools(station factory.Station) []string {
	var tools []string
	for _, t := range station.Tools {
		engine := slices.ContainsFunc(offeredTools, func(o mcpTool) bool { return o.name == t.Name })
		_, _, server := t.MCPServer()
		if !engine && !server && !slices.Contains(deferredTools, t.Name) {
			tools = append(tools, t.Name)
		}
	}
	return tools
}

// ToolInfo is an MCP tool as tools/list describes it.
type ToolInfo struct {
	Name        string
	Description string
	// InputSchema is the JSON schema of the tool's arguments.
	InputSchema json.RawMessage
}

// ToolResult is the text a tool call answers and whether it is an error the agent should see.
type ToolResult struct {
	Text    string
	IsError bool
}

type mcpTool struct {
	name string
	// listed tools are offered only at a station that lists them, spawning ones only at a station with spawns; the
	// others are given to every agent.
	listed   bool
	spawning bool
	info     func(station factory.Station) ToolInfo
	call     func(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error)
}

// offeredTools are the engine's tools that are wired, in the order tools/list answers them. Recreates the old engine's
// IMPLEMENTED_TOOLS (FactoryTools at 723c29a5).
var offeredTools = []mcpTool{
	{
		name: "report",
		info: func(factory.Station) ToolInfo {
			return ToolInfo{
				Name:        "report",
				Description: "Tell the person watching what you are doing now. Changes nothing.",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"progress":{"type":"string",` +
					`"description":"One short sentence."}},"required":["progress"],"additionalProperties":false}`),
			}
		},
		call: callReport,
	},
	{
		name: "finish",
		info: finishInfo,
		call: callFinish,
	},
	{
		name:   "fetch_design",
		listed: true,
		info: func(factory.Station) ToolInfo {
			return ToolInfo{
				Name: "fetch_design",
				Description: "Download the design files the issue names on `Design: <url> sha256:<hex>` lines into the " +
					"worktree's git-ignored design/ folder. Only https URLs on the allowed hosts, up to 10 MB, with a " +
					"matching sha256 are written. Takes no arguments.",
				InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			}
		},
		call: callFetchDesign,
	},
	listIssuesTool, openPRTool, pushBranchTool, readPRTool, commentPRTool, reviewPRTool, answerThreadTool, askPersonTool, spawnTool, waitTool, createSubissueTool, listSubissuesTool,
	startSubissueTool, mergeSubissueTool, skipSubissueTool, mergePRTool,
}

// offeredAt are the offeredTools given to the agent at station.
func offeredAt(station factory.Station) []mcpTool {
	var tools []mcpTool
	for _, t := range offeredTools {
		switch {
		case t.spawning:
			if len(station.Spawns) > 0 {
				tools = append(tools, t)
			}
		case !t.listed || slices.ContainsFunc(station.Tools, func(st factory.Tool) bool { return st.Name == t.name }):
			tools = append(tools, t)
		}
	}
	return tools
}

// pushingTools are the tools that push a branch to origin; a spawned run is never offered them, so its branch stays
// local for its spawner to take.
var pushingTools = []string{openPRName, pushBranchName}

// spawnedStation is station as a spawned agent works at it: without pushingTools.
func spawnedStation(station factory.Station) factory.Station {
	station.Tools = slices.DeleteFunc(slices.Clone(station.Tools), func(t factory.Tool) bool {
		return slices.Contains(pushingTools, t.Name)
	})
	return station
}

// writesCode reports whether station lets its agent change files: it lists Edit, Write or Bash.
func writesCode(station factory.Station) bool {
	return slices.ContainsFunc(station.Tools, func(t factory.Tool) bool {
		return t.Name == "Edit" || t.Name == "Write" || t.Name == "Bash"
	})
}

// ToolSet is the MCP tools offered to one running run.
type ToolSet struct {
	run     factory.StationRun
	station factory.Station
	engine  *Engine
	// pending is a review handed in but not stored yet, which counts as the latest of its station; nil for none.
	pending *pendingReview
	// visiting is the station of a visit still running, which counts toward its max_visits; empty for none.
	visiting string
	// continuing is the station of a held visit a settled hold goes on with, which its max_visits never bars.
	continuing string
	// servers are the MCP servers of the turn whose token let the request in; nil for none.
	servers *runServers
	// clients act on GitHub in the run's name; nil acts with the engine's own.
	clients *RunClients
	// read are reviews a pass read already, which judge the approvals on GitHub of their PR; nil reads them.
	read *passReviews
}

// RunClients are the GitHub clients a run's tools act with in the run's name, so the gateway refuses what the run's
// grant does not cover.
type RunClients struct {
	Pulls   Pulls
	Posters map[string]Poster
	Tickets TicketTracker
	Issues  TicketLister
}

// pulls reads and changes the run's PR for its tools.
func (s ToolSet) pulls() Pulls {
	if s.clients != nil {
		return s.clients.Pulls
	}
	return s.engine.Pulls
}

// tickets reads and changes the run's tickets for its tools; a ticket's state is the engine's to set.
func (s ToolSet) tickets() TicketTracker {
	if s.clients != nil {
		return s.clients.Tickets
	}
	return s.engine.Tickets
}

// issues lists the run's repo's tickets for its tools.
func (s ToolSet) issues() TicketLister {
	if s.clients != nil {
		return s.clients.Issues
	}
	return s.engine.Issues
}

// spawnRunID is the run's number when it is spawned and works in its own checkout, else 0.
func (s ToolSet) spawnRunID() int64 {
	if s.run.Spawner != nil {
		return s.run.ID
	}
	return 0
}

// MCPTools returns the tools of the run whose MCP token is token, and false when no run has it that is running or
// still in the turn that asked the person.
func (r *Engine) MCPTools(ctx context.Context, token string) (ToolSet, bool, error) {
	if token == "" {
		return ToolSet{}, false, nil
	}
	rr, ok, err := r.Store.LiveRunByMCPTokenHash(ctx, hashToken(token))
	if err != nil || !ok {
		return ToolSet{}, false, err
	}
	if rr.Waiting {
		if box, live := r.finishBox(rr.ID); !live || !box.hasAsked() {
			return ToolSet{}, false, nil
		}
	}
	stationName := rr.Station
	if rr.Spawner != nil {
		stationName = rr.RunStation
	}
	_, station, _ := r.findStation(rr.Factory, stationName)
	if rr.Spawner != nil {
		station = spawnedStation(station)
	}
	tools := ToolSet{run: rr, station: station, engine: r, servers: r.turnServers(rr.ID, hashToken(token))}
	if r.ForRun != nil {
		clients := r.ForRun(rr.ID, r.remote().RunAPIAuthorization(rr.ID), r.regrant(rr.ID))
		tools.clients = &clients
	}
	return tools, true, nil
}

// List returns the offered tools: the engine's, then the allowed tools of the run's MCP servers as <server>__<tool>.
func (s ToolSet) List() []ToolInfo {
	tools := offeredAt(s.station)
	serverTools := s.servers.list()
	infos := make([]ToolInfo, 0, len(tools)+len(serverTools))
	for _, t := range tools {
		infos = append(infos, t.info(s.station))
	}
	for _, t := range serverTools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		infos = append(infos, ToolInfo{Name: serverToolName(t), Description: t.Description, InputSchema: schema})
	}
	return infos
}

// Call runs the tool name with args. A tool that is not offered, arguments it refuses, or any call once the run or its
// agent has ended answer an error result; the error is only a failing store.
func (s ToolSet) Call(ctx context.Context, name string, args json.RawMessage) (ToolResult, error) {
	box, hasBox := s.engine.finishBox(s.run.ID)
	switch {
	case hasBox && box.finished():
		return runEnded, nil
	case hasBox && box.signInServer() != "":
		return waitsForSignIn, nil
	case hasBox && box.hasAsked() && name == askPersonName:
		return alreadyAsked, nil
	case hasBox && box.hasAsked():
		return runEnded, nil
	}
	done, admitted := s.engine.admitCall(s.run.ID)
	if !admitted {
		return runEnded, nil
	}
	defer done()
	for _, t := range offeredAt(s.station) {
		if t.name == name {
			return t.call(ctx, s, args)
		}
	}
	if result, signIn, ok := callServerTool(ctx, s.servers, name, args); ok {
		if signIn != "" && hasBox {
			box.holdForSignIn(signIn, signedInPrompt(signIn))
		}
		return result, nil
	}
	return ToolResult{Text: fmt.Sprintf("The tool %s is not offered at station %s.", name, s.run.Station), IsError: true}, nil
}

var waitsForSignIn = ToolResult{
	Text: "the run waits for a sign-in to an MCP server and goes on after it; end your turn", IsError: true,
}

var alreadyAsked = ToolResult{Text: "you already asked; end your turn", IsError: true}

var runEnded = ToolResult{Text: "the run has ended, so it can no longer change the ticket; end your turn", IsError: true}

func callReport(_ context.Context, _ ToolSet, args json.RawMessage) (ToolResult, error) {
	var in struct {
		Progress string `json:"progress"`
	}
	// Arguments that are not an object with a string progress leave it empty, which is refused below.
	_ = json.Unmarshal(args, &in)
	if strings.TrimSpace(in.Progress) == "" {
		return ToolResult{Text: "report needs progress: one short sentence on what you are doing now.", IsError: true}, nil
	}
	return ToolResult{Text: "ok"}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
