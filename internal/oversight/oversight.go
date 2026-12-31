// Package oversight holds the factory's own MCP tools, those a person's Claude Code calls over a connection to look
// after the factory: every tool's name, description, input schema, whether it writes, and its handler.
package oversight

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// Store reads the work items, their runs, history and the activity feed, and adds to a work item's history;
// *sqlite.Store is one.
type Store interface {
	// ListWorkItemsWithRuns lists every work item with its latest main-line run.
	ListWorkItemsWithRuns(ctx context.Context) ([]sqlite.WorkItemRun, error)
	// WorkItemDetail reads one work item; an unknown one answers sqlite.ErrNotFound.
	WorkItemDetail(ctx context.Context, letter string, number int) (sqlite.WorkItemDetail, error)
	// Runs lists every run of a work item; an unknown one answers sqlite.ErrNotFound.
	Runs(ctx context.Context, letter string, number int) ([]factory.Run, error)
	// LatestAgentRun reads an agent's latest run without its entries; an unknown work item or agent answers
	// sqlite.ErrNotFound.
	LatestAgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (factory.Run, error)
	// AgentRunSteps answers the newest limit entries of an agent's latest run with an id below before, or the newest of
	// all when before is 0, with the run as it was at that moment. An unknown work item or agent answers
	// sqlite.ErrNotFound, and a before that is no entry of the run sqlite.ErrNoStep.
	AgentRunSteps(ctx context.Context, letter string, number int, station string, agentNumber int, before int64,
		limit int) (sqlite.RunSteps, error)
	// AgentRunStep answers entry id of an agent's latest run, with the run as it was at that moment, and the errors of
	// AgentRunSteps.
	AgentRunStep(ctx context.Context, letter string, number int, station string, agentNumber int, id int64) (factory.Run,
		sqlite.RunStep, error)
	// Activity answers the newest limit events at or after since, and whether older ones were cut.
	Activity(ctx context.Context, since *time.Time, limit int) ([]activity.Event, bool, error)
	// FactoryEvents answers the newest limit pauses and resumes at or after since, and whether older ones were cut.
	FactoryEvents(ctx context.Context, since *time.Time, limit int) ([]factory.PauseEvent, bool, error)
	// WorkItemHistory lists what connections did to a work item, oldest first.
	WorkItemHistory(ctx context.Context, letter string, number int) ([]factory.HistoryEntry, error)
	// RunningAgents counts the agents still running: running runs, runs waiting on their spawns, and each run in active.
	RunningAgents(ctx context.Context, active []int64) (int, error)
}

// Engine retries work items, rereads their issues, replies to waiting agents, stops running runs, ends work items,
// grants review rounds, accepts PR heads as reviewed, and pauses and resumes the factory; *engine.Engine is one.
// Each method that takes a history adds it, when not nil, to the work item's history in the same change as its action.
type Engine interface {
	// Retry queues a new run of a work item whose latest run failed, with note for its agent; any other answers
	// engine.ErrNotRetryable, and an unknown work item an error wrapping sqlite.ErrNotFound.
	Retry(ctx context.Context, letter string, number int, note string, history *factory.HistoryEntry) error
	// RefreshIssue rereads a work item's issue from GitHub and stores it for its next run, reporting whether it
	// changed. It answers engine.ErrNoIssue, engine.ErrIssueUnreadable or sqlite.ErrNotFound when it cannot.
	RefreshIssue(ctx context.Context, letter string, number int, history *factory.HistoryEntry) (bool, error)
	// Reply hands text to agent agentNumber at station of a work item as the person's reply. An agent that is not
	// waiting answers engine.ErrNotWaiting, and an unknown work item or agent an error wrapping sqlite.ErrNotFound.
	Reply(ctx context.Context, letter string, number int, station string, agentNumber int, text string,
		history *factory.HistoryEntry) error
	// StopRun stops a running run and waits until it has ended as failed with reason; a run that is not running
	// answers engine.ErrNotRunning.
	StopRun(ctx context.Context, runID int64, reason string, history *factory.HistoryEntry) error
	// EndWorkItem moves a work item to End with summary as its last run's, only when GitHub says its PR is merged or
	// its issue closed, and answers those grounds. It answers a *engine.NotEndableError when neither holds, a
	// *engine.LiveRunError while a run has not ended, and an error wrapping sqlite.ErrNotFound for an unknown work item.
	EndWorkItem(ctx context.Context, letter string, number int, summary string,
		history *factory.HistoryEntry) (string, error)
	// GrantReviewRound gives a work item whose latest main-line run failed at a station's max_visits one more visit
	// there and retries it, answering the station; station, when not empty, must be it. Any other work item answers a
	// *engine.NotAtLimitError, and an unknown one an error wrapping sqlite.ErrNotFound.
	GrantReviewRound(ctx context.Context, letter string, number int, station string,
		history *factory.HistoryEntry) (string, error)
	// AcceptHead moves a work item's latest passing review to its PR's current head when GitHub says both heads have
	// the same tree. Any other work item answers a *engine.NotAcceptedError, and an unknown one an error wrapping
	// sqlite.ErrNotFound.
	AcceptHead(ctx context.Context, letter string, number int, history *factory.HistoryEntry) (engine.AcceptedHead,
		error)
	// Pause holds the factory's queued work from at on, for reason given by connection, while running agents finish; a
	// paused factory answers engine.ErrAlreadyPaused.
	Pause(ctx context.Context, at time.Time, connection, reason string) error
	// Resume ends the pause at at, for reason given by connection, so held work starts, and returns the pause it ended; a
	// factory that is not paused answers engine.ErrNotPaused.
	Resume(ctx context.Context, at time.Time, connection, reason string) (engine.Pause, error)
	// Paused answers the factory's pause and true while it is paused.
	Paused() (engine.Pause, bool)
	// ActiveRuns answers the runs whose agent's turn has not exited, also after it parked or ended its run.
	ActiveRuns() []int64
}

// Pulls reads a pull request and the checks on a commit from GitHub; *gateway.Client is one.
type Pulls interface {
	PullRequest(ctx context.Context, repo string, number int) (github.PullRequest, error)
	Checks(ctx context.Context, repo, sha string) ([]github.Check, error)
}

// Tool is one factory tool as a connection's owner and tools/list see it.
type Tool struct {
	Name        string
	Description string
	// InputSchema is the JSON schema of the tool's arguments.
	InputSchema json.RawMessage
	// Writes is whether the tool changes the factory rather than only reading it.
	Writes bool
	call   func(ctx context.Context, o *Oversight, args json.RawMessage) (engine.ToolResult, error)
	write  writeCall
}

// Available reports whether the tool can be called yet; only available tools can be granted to a connection.
func (t Tool) Available() bool { return t.call != nil || t.write != nil }

var noArguments = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)

const factoryStatusDescription = "Per factory: how many work items are running, waiting on a person (an agent asked " +
	"a question, or the work item is held at its station waiting for something), failed, and stalled. A work item is " +
	"stalled when it is not at End and its latest main-line run is neither running, queued, waiting nor failed and it " +
	"has no hold, so nothing will move it. Also whether the factory is paused and, when it is, pausedSince (RFC " +
	"3339), pausedBy (the connection that paused it) and pauseReason; and runningAgents, how many agents still run " +
	"(running, or waiting on agents they spawned). It is a current count: 0 while paused means it is idle now, and it " +
	"stays safe to restart only while the factory stays paused and nobody replies to a waiting agent until the restart."

// catalogue is every factory tool, in the order tools/list answers them. Tools without a handler are known by name
// so that approvals can be checked against them, but cannot be granted yet.
var catalogue = []Tool{
	{Name: "factory_status", Description: factoryStatusDescription, InputSchema: noArguments, call: callFactoryStatus},
	{
		Name: "list_work_items", Description: listWorkItemsDescription, InputSchema: listWorkItemsSchema,
		call: callListWorkItems,
	},
	{Name: "get_work_item", Description: getWorkItemDescription, InputSchema: getWorkItemSchema, call: callGetWorkItem},
	{Name: "read_run", Description: readRunDescription, InputSchema: readRunSchema, call: callReadRun},
	{Name: "activity", Description: activityDescription, InputSchema: activitySchema, call: callActivity},
	{Name: "retry", Description: retryDescription, InputSchema: retrySchema, Writes: true, write: callRetry},
	{Name: "reply", Description: replyDescription, InputSchema: replySchema, Writes: true, write: callReply},
	{Name: "stop_run", Description: stopRunDescription, InputSchema: stopRunSchema, Writes: true, write: callStopRun},
	{Name: "pause", Description: pauseDescription, InputSchema: pauseSchema, Writes: true, write: callPause},
	{Name: "resume", Description: resumeDescription, InputSchema: pauseSchema, Writes: true, write: callResume},
	{
		Name: "refresh_issue", Description: refreshIssueDescription, InputSchema: refreshIssueSchema, Writes: true,
		write: callRefreshIssue,
	},
	{
		Name: "end_work_item", Description: endWorkItemDescription, InputSchema: endWorkItemSchema, Writes: true,
		write: callEndWorkItem,
	},
	{
		Name: "grant_review_round", Description: grantReviewRoundDescription, InputSchema: grantReviewRoundSchema,
		Writes: true, write: callGrantReviewRound,
	},
	{
		Name: "accept_head", Description: acceptHeadDescription, InputSchema: acceptHeadSchema, Writes: true,
		write: callAcceptHead,
	},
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

// Oversight answers the factory tools from the store, the definition, GitHub and the engine.
type Oversight struct {
	workItems  Store
	definition *definition.Holder
	pulls      Pulls
	engine     Engine
	now        func() time.Time
}

// New returns the factory tools reading work items from workItems, factories from def and pull requests from pulls,
// and retrying through engine; a nil pulls is GitHub that cannot be read. now stamps history entries.
func New(workItems Store, def *definition.Holder, pulls Pulls, engine Engine, now func() time.Time) *Oversight {
	return &Oversight{workItems: workItems, definition: def, pulls: pulls, engine: engine, now: now}
}

// ToolSet is the factory tools one connection was given.
type ToolSet struct {
	oversight  *Oversight
	connection string
	granted    []string
}

// For returns the tools named granted to the connection named connection, whose name its writes record.
func (o *Oversight) For(connection string, granted []string) ToolSet {
	return ToolSet{oversight: o, connection: connection, granted: slices.Clone(granted)}
}

// List returns the granted tools.
func (s ToolSet) List() []engine.ToolInfo {
	var infos []engine.ToolInfo
	for _, t := range catalogue {
		if t.Available() && slices.Contains(s.granted, t.Name) {
			infos = append(infos, engine.ToolInfo{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
	}
	return infos
}

// Call runs the tool name with args. A tool the connection was not given, known or not, answers an error result; the
// error is only a failing store.
func (s ToolSet) Call(ctx context.Context, name string, args json.RawMessage) (engine.ToolResult, error) {
	i := slices.IndexFunc(catalogue, func(t Tool) bool { return t.Name == name })
	if i < 0 || !catalogue[i].Available() || !slices.Contains(s.granted, name) {
		return engine.ToolResult{Text: fmt.Sprintf("This connection was not given the tool %s.", name), IsError: true}, nil
	}
	if t := catalogue[i]; t.write != nil {
		return s.callWrite(ctx, t, args)
	}
	return catalogue[i].call(ctx, s.oversight, args)
}
