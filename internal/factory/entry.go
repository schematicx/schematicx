package factory

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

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
	// KindAnswer is never stored as an entry of its own: it sets the answer of a call of a tools entry before it.
	KindAnswer = "answer"
)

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

// The states of a tool call.
const (
	ToolOK     = "ok"
	ToolFailed = "failed"
	// ToolRunning and ToolUnanswered are how a call without an answer is shown, by its run's status; never stored.
	ToolRunning    = "running"
	ToolUnanswered = "unanswered"
)

// NoAnswerRecorded is the detail a call is shown with when its run no longer runs and gave it no answer.
const NoAnswerRecorded = "no answer recorded"

// ToolCall is one tool call: in the shape of ToolCallWire in web/src/types.ts the tool, what it was called on and the
// first line of its result, and, kept for reading a run but not sent to the page, its ID in the program's stream, its
// Input and the text of its answer, Output, each with how many characters were left out of its middle, and Waiting
// while its answer has not come.
type ToolCall struct {
	Name      string `json:"name"`
	Arg       string `json:"arg"`
	Detail    string `json:"detail"`
	State     string `json:"state"`
	ID        string `json:"id,omitempty"`
	Input     string `json:"input,omitempty"`
	InputCut  int    `json:"input_cut,omitempty"`
	Output    string `json:"output,omitempty"`
	OutputCut int    `json:"output_cut,omitempty"`
	Waiting   bool   `json:"waiting,omitempty"`
}

// AnswerData is an answer's data: the call ID it answers, the text of the answer with how many characters were left out
// of it, and the call's state and detail.
type AnswerData struct {
	ID        string `json:"id"`
	State     string `json:"state,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Output    string `json:"output,omitempty"`
	OutputCut int    `json:"output_cut,omitempty"`
}

// Answer sets c's answer from a and ends the wait.
func (c *ToolCall) Answer(a AnswerData) {
	c.Output, c.OutputCut = a.Output, a.OutputCut
	c.Waiting = false
	if a.State != "" {
		c.State = a.State
	}
	if a.Detail != "" {
		c.Detail = a.Detail
	}
}

// shownIn is c as a run of status shows it: one without an answer is running only while the run is.
func (c ToolCall) shownIn(status Status) ToolCall {
	if !c.Waiting {
		return c
	}
	c.Waiting = false
	if status == RunRunning {
		c.State = ToolRunning
	} else {
		c.State, c.Detail = ToolUnanswered, NoAnswerRecorded
	}
	return c
}

// ShownIn is e as a run of status shows it: the calls of a tools entry that have no answer are running while the run
// is, and else unanswered.
func (e Entry) ShownIn(status Status) (Entry, error) {
	if e.Kind != KindTools {
		return e, nil
	}
	var d ToolsData
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return Entry{}, fmt.Errorf("tools entry %d: %w", e.Seq, err)
	}
	if !slices.ContainsFunc(d.Tools, func(c ToolCall) bool { return c.Waiting }) {
		return e, nil
	}
	for i, c := range d.Tools {
		d.Tools[i] = c.shownIn(status)
	}
	data, err := json.Marshal(d)
	if err != nil {
		return Entry{}, fmt.Errorf("tools entry %d: %w", e.Seq, err)
	}
	e.Data = data
	return e, nil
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
	// EventSignInNeeded records that the run waits, its agent not started, for a sign-in to the MCP server Server.
	EventSignInNeeded = "sign_in_needed"
	// EventSignedIn records that the MCP server Server a run waited for has usable access, so the run starts again.
	EventSignedIn = "signed_in"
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
	// Server is the MCP server a sign_in_needed or signed_in event names.
	Server string `json:"server,omitempty"`
}

// The actions a subissue entry records.
const (
	SubissuePlanned = "planned"
	SubissueStarted = "started"
	SubissueMerged  = "merged"
	SubissueFailed  = "failed"
	SubissueSkipped = "skipped"
	// SubissueUnlinked is an issue created for a task but not made a sub-issue of the work item's issue.
	SubissueUnlinked = "unlinked"
)

// SubissueData is a subissue entry's data: what happened to sub-issue Number of the work item's issue, and when.
type SubissueData struct {
	Action string `json:"action"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	At     string `json:"at"`
	// Key and URL name a sub-task of a tracker other than GitHub (ABC-13), whose Number alone names no ticket; both are
	// "" for a GitHub sub-issue.
	Key string `json:"key,omitempty"`
	URL string `json:"url,omitempty"`
	// LeftOpen marks a skip the tracker could not close, so the sub-task counts as skipped while it shows open.
	LeftOpen bool `json:"left_open,omitempty"`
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
