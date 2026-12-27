// Package run runs a work item's agent at its station: a git worktree, `claude -p` in it, its output stream stored as
// entries, and the run's end state.
package run

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Status is where a run stands.
type Status string

// A run is queued until the runner starts it, running until claude exits, then done or failed. A running run whose
// agent asked the person a question waits, holding no working slot, until the reply.
const (
	Queued  Status = "queued"
	Running Status = "running"
	Waiting Status = "waiting"
	Done    Status = "done"
	Failed  Status = "failed"
)

// ErrStatusDiffers is a store's answer when a work item's latest run does not have the status a change requires.
var ErrStatusDiffers = errors.New("the latest run's status differs")

// ErrNotRetryable is Retry's answer for a work item whose latest run has not failed.
var ErrNotRetryable = errors.New("only a work item whose latest run failed can be retried")

// ErrNoIssue is RefreshIssue's answer for a work item that has no GitHub issue, such as a scheduled one.
var ErrNoIssue = errors.New("the work item has no GitHub issue")

// ErrIssueUnreadable is RefreshIssue's answer when GitHub cannot be read or answers an error.
var ErrIssueUnreadable = errors.New("the issue cannot be read from GitHub")

// ErrHoldEnded is a store's answer to a review request on a hold that has ended, so the request is not posted.
var ErrHoldEnded = errors.New("the hold has ended")

// The kinds of entry a run holds.
const (
	KindIssue    = "issue"
	KindHandoff  = "handoff"
	KindMessage  = "message"
	KindTools    = "tools"
	KindReport   = "report"
	KindQuestion = "question"
	KindReply    = "reply"
	KindEvent    = "event"
	KindSubissue = "subissue"
	KindComment  = "comment"
	KindDone     = "done"
	KindFailed   = "failed"
)

// Run is one agent run of a work item at a station: one agent's visit, numbered 1, 2, … per station on the work item.
type Run struct {
	ID            int64
	Station       string
	Number        int
	Status        Status
	FailureReason string
	StartedAt     time.Time
	// EndedAt is zero while the run is running.
	EndedAt      time.Time
	InputTokens  int64
	OutputTokens int64
	// CacheReadTokens and CacheCreationTokens are the input read from and written to the provider's cache, apart from
	// InputTokens; claude's runs stored before migration 0025 have both folded into InputTokens.
	CacheReadTokens     int64
	CacheCreationTokens int64
	// Provider is the CLI the run's agent ran on, definition.ProviderClaude or ProviderCodex; Model is the model it
	// was given, empty for the CLI's default.
	Provider string
	Model    string
	// Finish is zero unless the run ended done.
	Finish Finish
	// SessionID is claude's session of the run, empty until its stream names it.
	SessionID string
	// Question is what the agent asked the person through ask_person, empty unless it asked.
	Question string
	// WaitsOnSpawns is set while the run waits, through wait, for the runs it spawned rather than for the person.
	WaitsOnSpawns bool
	// Replied is set while the run waits with the person's reply that the runner has not resumed it on yet.
	Replied bool
	// SpawnedBy is the agent that spawned the run, nil on the work item's main line; SpawnTitle is the part of the
	// work it was given, and Depth is 0 on the main line and one above its spawner's for a spawned run.
	SpawnedBy  *SpawnedBy
	SpawnTitle string
	Depth      int
}

// Finish is what the agent handed in through the finish tool.
type Finish struct {
	// Summary ends in the line "Next: **<Station>**".
	Summary string
	Short   string
	// Outcome is empty at a station with one exit.
	Outcome string
	// Next is the name of the station the run's exit leads to, or "end".
	Next string
	// ReviewedHead is the PR's head commit a passing review approved, "" for any other finish.
	ReviewedHead string
	// HoldFor is a waits_for value that holds the work item at its station once the run ends, "" for none.
	HoldFor string
}

// Agent is one agent of a work item, its station and number, with its latest run's id, status, end, finish and
// provider.
type Agent struct {
	RunID    int64
	Station  string
	Number   int
	Status   Status
	EndedAt  time.Time
	Finish   Finish
	Provider string
}

// Move is where a done run sent its work item: the station and the number of the agent queued there, 0 at a wait
// station, where no agent runs.
type Move struct {
	Station string
	Number  int
}

// WaitStation is what a move's target station waits for and the station it leads to once that happens, when the
// target is a wait station; the zero value is a station with an agent.
type WaitStation struct {
	WaitFor string
	Next    string
}

// Arrival is where a finish moves its work item: Station, which may be End, with Wait describing it when it is a wait
// station, and an event entry for each station skipped on the way there, in order.
type Arrival struct {
	Station string
	Wait    WaitStation
	Skipped []Entry
}

// End is the exit that ends a work item's way through its factory.
const End = "end"

// Elapsed is how long the run has taken: up to now while running, else up to its end.
func (r Run) Elapsed(now time.Time) time.Duration {
	if r.EndedAt.IsZero() {
		return now.Sub(r.StartedAt)
	}
	return r.EndedAt.Sub(r.StartedAt)
}

// RunningRun is a running run with its work item letter-number and the work item's GitHub repository.
type RunningRun struct {
	ID     int64
	Letter string
	Number int
	Repo   string
	// ParentRunID is the run that spawned this one, 0 for a run on the work item's main line.
	ParentRunID int64
}

// UnwaitedPullRequest is the pull request PR in Repo of the work item Letter-Number, which no wait holds, with RunID
// the work item's latest run.
type UnwaitedPullRequest struct {
	RunID  int64
	Letter string
	Number int
	Repo   string
	PR     int
}

// StationRun is a running run with the factory and station its work item is at, and the station the run is an agent
// of, which differs from Station once the work item has moved on, or for a spawned run.
type StationRun struct {
	RunningRun
	Factory     string
	Station     string
	RunStation  string
	AgentNumber int
	// Depth is 0 on the work item's main line and one above its spawner's for a spawned run.
	Depth int
	// Spawner is the agent that spawned the run, nil on the main line.
	Spawner *SpawnedBy
	// Waiting is set when the run's agent has asked the person and the run waits for the reply.
	Waiting bool
	// Issue is the work item's GitHub issue number, 0 when it has none.
	Issue int
	// TicketKey is the key of the work item's ticket, "" when it has none.
	TicketKey string
}

// ticketKey is t's key, "" when t is nil.
func ticketKey(t *ticket.Ticket) string {
	if t == nil {
		return ""
	}
	return t.Key
}

// spawnAgent is the run's agent when the run is spawned, nil on the main line.
func (sr StationRun) spawnAgent() *AgentRef {
	if sr.Spawner == nil {
		return nil
	}
	return &AgentRef{Station: sr.RunStation, Number: sr.AgentNumber}
}

// Entry is one thing that happened in a run, oldest first: the issue it started from, a message, the outcome.
type Entry struct {
	// Seq is the work item's change count once the entry was added.
	Seq  int64
	Kind string
	// Data is the entry's fields as a JSON object, in the shape of RunEntryWire in web/src/types.ts without kind.
	Data json.RawMessage
	At   time.Time
}

// IssueData is an issue entry's data: the issue the run started from and the label that started it.
type IssueData struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Label string `json:"label"`
	At    string `json:"at"`
}

// HandoffData is a handoff entry's data: what the previous agent of the work item handed in, and a line per earlier
// agent in start order, "<Station> (<number>): <short>".
type HandoffData struct {
	From    string   `json:"from"`
	At      string   `json:"at"`
	Text    string   `json:"text"`
	Outcome string   `json:"outcome,omitempty"`
	Earlier []string `json:"earlier"`
	// Conflict is the PR whose conflict with its base ended the hold of the previous agent's run, 0 when none did.
	Conflict int `json:"conflict,omitempty"`
}

// MessageData is a message entry's data: text the agent wrote.
type MessageData struct {
	Text string `json:"text"`
}

// ReportData is a report entry's data: the progress sentence the agent gave the report tool.
type ReportData struct {
	Text string `json:"text"`
}

// ToolsData is a tools entry's data: the tool calls of one assistant message with their results, in order.
type ToolsData struct {
	Tools []ToolCall `json:"tools"`
}

// The states of a finished tool call.
const (
	ToolOK     = "ok"
	ToolFailed = "failed"
)

// ToolCall is one tool call in the shape of ToolCallWire in web/src/types.ts: the tool, what it was called on and the
// first line of its result.
type ToolCall struct {
	Name   string `json:"name"`
	Arg    string `json:"arg"`
	Detail string `json:"detail"`
	State  string `json:"state"`
}

// QuestionData is a question entry's data: what the agent asked the person and when.
type QuestionData struct {
	Text string `json:"text"`
	At   string `json:"at"`
}

// ReplyData is a reply entry's data: the person's reply to the agent's question and when it came.
type ReplyData struct {
	Text string `json:"text"`
	At   string `json:"at"`
}

// The kinds of event entry: what a held work item waited for happened, its PR closed while its checks ran, as a
// retried run's entry after its issue, that the run works from issue text changed on GitHub since the run before, or
// that the provider could not resume a context: resume station's earlier session or thread, so the run went on in a
// fresh one, or that the work item's tracker answered that it cannot create sub-tasks.
const (
	EventMerged            = "merged"
	EventApproved          = "approved"
	EventChangesRequested  = "changes_requested"
	EventThreadsOpen       = "threads_open"
	EventConflict          = "conflict"
	EventReplied           = "replied"
	EventSettled           = "settled"
	EventClosed            = "closed"
	EventIssueUpdated      = "issue_updated"
	EventSkipped           = "skipped"
	EventSessionNotResumed = "session_not_resumed"
	EventNoSubTasks        = "no_sub_tasks"
	// EventBranchUpdated records that GitHub accepted merge_pr's request to update a behind PR's branch from its head Head.
	EventBranchUpdated = "branch_updated"
)

// EventData is an event entry's data: what happened that a held work item waited for, the PR it happened to, if any,
// and when it was seen. The field is "event", not "kind", as the web API puts the entry's own kind under "kind".
type EventData struct {
	Event string `json:"event"`
	PR    int    `json:"pr,omitempty"`
	At    string `json:"at"`
	// Unreported is set on the settled event of a hold for a PR's mergeability that GitHub never reported in time.
	Unreported bool `json:"unreported,omitempty"`
	// Station is the station a skipped event passed over.
	Station string `json:"station,omitempty"`
	// Head is the PR's head before the update a branch_updated event records.
	Head string `json:"head,omitempty"`
}

// The actions a subissue entry records.
const (
	SubissuePlanned = "planned"
	SubissueStarted = "started"
	SubissueMerged  = "merged"
	SubissueFailed  = "failed"
	SubissueSkipped = "skipped"
)

// SubissueData is a subissue entry's data: what happened to sub-issue Number of the work item's issue, and when.
type SubissueData struct {
	Action string `json:"action"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	At     string `json:"at"`
}

// CommentData is a comment entry's data: the full Text the agent posted as a comment on the work item's PR #PR, and
// when.
type CommentData struct {
	PR   int    `json:"pr"`
	Text string `json:"text"`
	At   string `json:"at"`
	// Thread is the path:line of the review thread the comment answers, "" for a comment in the PR's conversation.
	Thread string `json:"thread,omitempty"`
	// ThreadID is the GitHub id of that review thread, which tells apart two threads on the same path:line.
	ThreadID string `json:"thread_id,omitempty"`
}

// WaitPRMerged is the waits_for value of a station that holds a work item, once its agent finished, until its PR
// merges.
const WaitPRMerged = "pr_merged"

// WaitPersonApproval is the waits_for value of a station that holds a work item, once its agent finished, until a
// trusted person approves its PR's head commit or merges the PR.
const WaitPersonApproval = "person_approval"

// WaitPRSettled is the waits_for value merge_pr holds a work item with, once its agent's run ended, until GitHub has
// finished with its PR's head: no check on it still runs. Engine-only, no station's waits_for; the hold's exit is the
// station itself, so merge runs again.
const WaitPRSettled = "pr_settled"

// WaitGitHubApprovals is the waits_for value finish holds a work item with, once its agent's run ended, until the
// approvals on GitHub its chosen exit requires, from outside reviewers or a person, are all in or one requests changes.
// Engine-only, no station's waits_for; the hold's exit is the station itself and its outcome the exit chosen.
const WaitGitHubApprovals = "github_approvals"

// WaitPersonReply is the waits_for value of a station that holds a work item, once its agent finished, until a trusted
// person replies on an unresolved review thread of its PR.
const WaitPersonReply = "person_reply"

// WaitingOn is who a work item waiting for waitFor waits on, as the web API names it: "github" for a PR wait, "" for a
// value it does not know.
func WaitingOn(waitFor string) string {
	switch waitFor {
	case WaitPRMerged, WaitPersonApproval, WaitPersonReply, WaitPRSettled, WaitGitHubApprovals:
		return "github"
	}
	return ""
}

// Wait is a work item held at its station after its agent finished: the run that finished, what the station waits
// for, the exit the agent chose and the work item's PR, 0 when it has none.
type Wait struct {
	// RunID is the held run, which settling the wait appends its event entry to.
	RunID   int64
	Item    workitem.WorkItem
	WaitFor string
	Next    string
	Outcome string
	PR      int
	// HeldAt is when the hold began: the end of the held run, or the move into a wait station after an earlier hold.
	HeldAt time.Time
	// Answered holds the ids of the review comments a person_reply wait already resumed the agent for.
	Answered []string
}

// ReviewRequestPost is a review request posted, or tried, at At in Repo on the hold that began at HeldAt, with the
// reviewer, tries and interval its repo.yaml named then.
type ReviewRequestPost struct {
	HeldAt   time.Time
	Repo     string
	Reviewer string
	Tries    int
	Every    time.Duration
	At       time.Time
}

// ReviewAsking is how a hold's reviewer was asked again: Asked requests out of Tries, the last at LastAsked, Every
// apart, Tries and Every as the repo.yaml named them at the engine's latest pass, Head the PR's head the engine last
// saw, "" before it looked, and whether it saw Reviewer give a verdict on Head after the last request.
type ReviewAsking struct {
	Reviewer  string
	Asked     int
	Tries     int
	Every     time.Duration
	LastAsked time.Time
	Head      string
	Reviewed  bool
}

// SpentTries reports whether the hold got all its requests, so the engine asks no more.
func (a ReviewAsking) SpentTries() bool {
	return a.Tries > 0 && a.Asked >= a.Tries
}

// SilentReviewer is the reviewer while the hold is spent at now, so it waits for a person: it got all its requests,
// the last at least Every before now, and the reviewer gave no verdict on the head since; "" otherwise.
func (a ReviewAsking) SilentReviewer(now time.Time) string {
	if !a.SpentTries() || a.Reviewed || now.Sub(a.LastAsked) < a.Every {
		return ""
	}
	return a.Reviewer
}

// QueuedResume is how a queued run resumes its agent's session instead of starting fresh: the session and the prompt
// of the resuming turn, both "" for a fresh start. A codex retry has the failed run's thread and no prompt: it resumes
// the thread with the prompt a fresh start gets.
type QueuedResume struct {
	Session string
	Prompt  string
	// IssueUpdated is set when the Retry that queued the run found the issue text changed on GitHub.
	IssueUpdated bool
	// Note is the person's note on the Retry that queued the run, "" without one.
	Note string
}

// EarlierSession is the claude session of a work item's latest done main-line run at a station on an earlier visit, the
// issue text that run started with, and the station prompt the session held then, when PromptKnown.
type EarlierSession struct {
	Session     string
	Issue       IssueText
	Prompt      string
	PromptKnown bool
}

// IssueText is an issue's title and body.
type IssueText struct {
	Title string
	Body  string
}

// SpawnedBy is the agent that spawned a run: its run, station and number.
type SpawnedBy struct {
	RunID   int64
	Station string
	Number  int
}

// QueuedSpawn is a queued spawned run of agent Number at Station on Item, with the title and message its spawner gave
// it and its depth below the main line.
type QueuedSpawn struct {
	ID        int64
	Item      workitem.WorkItem
	Station   string
	Number    int
	SpawnedBy SpawnedBy
	Title     string
	Message   string
	Depth     int
}

// SpawnTally counts the spawns of every run of one agent: those whose results are not collected yet, and all of them
// by station.
type SpawnTally struct {
	Uncollected int
	ByStation   map[string]int
}

// Spawn is a spawned run of an agent: its station and number, the local branch it works on, "" for a read-only spawn
// or one not started yet, and whether it has ended, done or failed.
type Spawn struct {
	RunID   int64
	Station string
	Number  int
	Branch  string
	Ended   bool
}

// WaitingSpawner is a run that waits on its spawns, every one of which it has not collected having ended: its work
// item and, when it is a spawned run itself, its own spawn.
type WaitingSpawner struct {
	ID    int64
	Item  workitem.WorkItem
	Spawn *QueuedSpawn
}

// Collected is what collecting a spawner's spawns gives: their results, oldest first, the spawner's claude session and
// the tokens its turns so far used, and the work item's seq after the change.
type Collected struct {
	Results []SpawnResult
	Session string
	Usage   Usage
	Seq     int64
}

// SpawnResult is what a spawned run of agent Number at Station, given Title, hands its spawner: a done run's Outcome,
// "" when its station has none, and Summary, or a failed run's Reason, and the Branch it worked on, "" for a read-only
// spawn.
type SpawnResult struct {
	Station string
	Number  int
	Title   string
	Status  Status
	Outcome string
	Summary string
	Reason  string
	Branch  string
}

// EndData is a done or failed entry's data: when the run ended and the agent's final text or why it failed, and for
// a done run the outcome it chose, if any, and the station its exit leads to.
type EndData struct {
	At      string `json:"at"`
	Text    string `json:"text"`
	Outcome string `json:"outcome,omitempty"`
	Next    string `json:"next,omitempty"`
}

// NewEntry is an entry of kind with data encoded as JSON, made at at.
func NewEntry(kind string, data any, at time.Time) (Entry, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return Entry{}, err
	}
	return Entry{Kind: kind, Data: raw, At: at}, nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
