package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/definition"
)

// MCPServerName is the name claude knows the factory's MCP server by; its tools reach claude as mcp__<name>__<tool>.
const MCPServerName = "schematicx"

const mcpToolPrefix = "mcp__" + MCPServerName + "__"

// engineTools are the MCP tools this engine serves, given to every agent as docs/definition.md says. Recreates the old
// engine's IMPLEMENTED_TOOLS (FactoryTools at 723c29a5).
var engineTools = []string{"report", "finish"}

// deferredTools are the factory tools docs/definition.md names that this engine does not implement yet; a station
// listing one cannot run.
var deferredTools = []string{
	"ask_person", "spawn", "wait", "open_pr", "push_branch", "merge_pr", "open_spec_pr", "create_gh_issue",
	"create_subissue", "start_subissue", "merge_subissue", "skip_subissue", "read_pr", "list_subissues",
	"attach_evidence", "code_health", "fetch_design", "list_issues",
}

// firstDeferredTool is the first tool station lists that this engine does not implement yet.
func firstDeferredTool(station definition.Station) (string, bool) {
	for _, t := range station.Tools {
		if slices.Contains(deferredTools, t.Name) {
			return t.Name, true
		}
	}
	return "", false
}

// builtinTools are the tools station lists that claude itself provides: neither the engine's nor deferred ones.
func builtinTools(station definition.Station) []string {
	var tools []string
	for _, t := range station.Tools {
		if !slices.Contains(engineTools, t.Name) && !slices.Contains(deferredTools, t.Name) {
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
	info func(station definition.Station) ToolInfo
	call func(ctx context.Context, s ToolSet, args json.RawMessage) (ToolResult, error)
}

// offeredTools are the engine's tools that are wired, in the order tools/list answers them.
var offeredTools = []mcpTool{{
	name: "report",
	info: func(definition.Station) ToolInfo {
		return ToolInfo{
			Name:        "report",
			Description: "Tell the person watching what you are doing now. Changes nothing.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"progress":{"type":"string",` +
				`"description":"One short sentence."}},"required":["progress"],"additionalProperties":false}`),
		}
	},
	call: callReport,
}, {
	name: "finish",
	info: finishInfo,
	call: callFinish,
}}

// offeredToolNames are the names of offeredTools.
func offeredToolNames() []string {
	names := make([]string, 0, len(offeredTools))
	for _, t := range offeredTools {
		names = append(names, t.name)
	}
	return names
}

// ToolSet is the MCP tools offered to one running run.
type ToolSet struct {
	run     StationRun
	station definition.Station
	runner  *Runner
}

// MCPTools returns the tools of the running run whose MCP token is token, and false when no running run has it.
func (r *Runner) MCPTools(ctx context.Context, token string) (ToolSet, bool, error) {
	if token == "" {
		return ToolSet{}, false, nil
	}
	rr, ok, err := r.Store.RunningRunByMCPTokenHash(ctx, hashToken(token))
	if err != nil || !ok {
		return ToolSet{}, false, err
	}
	_, station, _ := r.findStation(rr.Factory, rr.Station)
	return ToolSet{run: rr, station: station, runner: r}, true, nil
}

// List returns the offered tools.
func (s ToolSet) List() []ToolInfo {
	infos := make([]ToolInfo, 0, len(offeredTools))
	for _, t := range offeredTools {
		infos = append(infos, t.info(s.station))
	}
	return infos
}

// Call runs the tool name with args. A tool that is not offered, arguments it refuses, or any call once the run has
// finished answer an error result; the error is only a failing store.
func (s ToolSet) Call(ctx context.Context, name string, args json.RawMessage) (ToolResult, error) {
	if box, ok := s.runner.finishBox(s.run.ID); ok && box.finished() {
		return runEnded, nil
	}
	for _, t := range offeredTools {
		if t.name == name {
			return t.call(ctx, s, args)
		}
	}
	return ToolResult{Text: fmt.Sprintf("The tool %s is not offered at station %s.", name, s.run.Station), IsError: true}, nil
}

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
