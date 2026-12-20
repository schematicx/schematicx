// Package oversight holds the factory's own MCP tools, those a person's Claude Code calls over a connection to look
// after the factory: every tool's name, description, input schema, whether it writes, and its handler.
package oversight

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
)

// WorkItems lists every work item with its latest main-line run; *store.Store is one.
type WorkItems interface {
	ListWorkItemsWithRuns(ctx context.Context) ([]store.WorkItemRun, error)
}

// Tool is one factory tool as a connection's owner and tools/list see it.
type Tool struct {
	Name        string
	Description string
	// InputSchema is the JSON schema of the tool's arguments.
	InputSchema json.RawMessage
	// Writes is whether the tool changes the factory rather than only reading it.
	Writes bool
	call   func(ctx context.Context, o *Oversight, args json.RawMessage) (run.ToolResult, error)
}

// Available reports whether the tool can be called yet; only available tools can be granted to a connection.
func (t Tool) Available() bool { return t.call != nil }

var noArguments = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)

const factoryStatusDescription = "Per factory: how many work items are running, waiting on a person (an agent asked " +
	"a question, or the work item is held at its station waiting for something), failed, and stalled. A work item is " +
	"stalled when it is not at End and its latest main-line run is neither running, queued, waiting nor failed and it " +
	"has no hold, so nothing will move it."

// catalogue is every factory tool, in the order tools/list answers them. Tools without a handler are known by name
// so that approvals can be checked against them, but cannot be granted yet.
var catalogue = []Tool{
	{Name: "factory_status", Description: factoryStatusDescription, InputSchema: noArguments, call: callFactoryStatus},
	{Name: "list_work_items", Description: "List the work items of the factories.", InputSchema: noArguments},
	{Name: "get_work_item", Description: "Read one work item with its agents.", InputSchema: noArguments},
	{Name: "read_run", Description: "Read an agent's run with its entries.", InputSchema: noArguments},
	{Name: "activity", Description: "Read what happened in the factory lately.", InputSchema: noArguments},
	{Name: "retry", Description: "Run a failed work item again.", InputSchema: noArguments, Writes: true},
	{Name: "reply", Description: "Answer an agent waiting for the person.", InputSchema: noArguments, Writes: true},
	{Name: "stop_run", Description: "Stop a running agent.", InputSchema: noArguments, Writes: true},
	{Name: "refresh_issue", Description: "Read a work item's issue from GitHub again.", InputSchema: noArguments, Writes: true},
	{Name: "end_work_item", Description: "Move a work item to End.", InputSchema: noArguments, Writes: true},
	{
		Name: "grant_review_round", Description: "Allow one more review round for a work item.",
		InputSchema: noArguments, Writes: true,
	},
	{Name: "accept_head", Description: "Accept a pull request's head as reviewed.", InputSchema: noArguments, Writes: true},
}

// Tools returns every factory tool, available or not.
func Tools() []Tool {
	return slices.Clone(catalogue)
}

// Grantable reports whether name is an available factory tool.
func Grantable(name string) bool {
	i := slices.IndexFunc(catalogue, func(t Tool) bool { return t.Name == name })
	return i >= 0 && catalogue[i].Available()
}

// Oversight answers the factory tools from the store and the definition.
type Oversight struct {
	workItems  WorkItems
	definition *definition.Holder
}

// New returns the factory tools reading work items from workItems and factories from def.
func New(workItems WorkItems, def *definition.Holder) *Oversight {
	return &Oversight{workItems: workItems, definition: def}
}

// ToolSet is the factory tools one connection was given.
type ToolSet struct {
	oversight *Oversight
	granted   []string
}

// For returns the tools named granted.
func (o *Oversight) For(granted []string) ToolSet {
	return ToolSet{oversight: o, granted: slices.Clone(granted)}
}

// List returns the granted tools.
func (s ToolSet) List() []run.ToolInfo {
	var infos []run.ToolInfo
	for _, t := range catalogue {
		if t.Available() && slices.Contains(s.granted, t.Name) {
			infos = append(infos, run.ToolInfo{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
	}
	return infos
}

// Call runs the tool name with args. A tool the connection was not given, known or not, answers an error result; the
// error is only a failing store.
func (s ToolSet) Call(ctx context.Context, name string, args json.RawMessage) (run.ToolResult, error) {
	i := slices.IndexFunc(catalogue, func(t Tool) bool { return t.Name == name })
	if i < 0 || !catalogue[i].Available() || !slices.Contains(s.granted, name) {
		return run.ToolResult{Text: fmt.Sprintf("This connection was not given the tool %s.", name), IsError: true}, nil
	}
	return catalogue[i].call(ctx, s.oversight, args)
}
