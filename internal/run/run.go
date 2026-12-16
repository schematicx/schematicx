// Package run runs a work item's agent at its station: a git worktree, `claude -p` in it, its output stream stored as
// entries, and the run's end state.
package run

import (
	"encoding/json"
	"errors"
	"time"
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

// The kinds of entry a run holds.
const (
	KindIssue    = "issue"
	KindHandoff  = "handoff"
	KindMessage  = "message"
	KindTools    = "tools"
	KindQuestion = "question"
	KindReply    = "reply"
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
	// Finish is zero unless the run ended done.
	Finish Finish
	// SessionID is claude's session of the run, empty until its stream names it.
	SessionID string
	// Question is what the agent asked the person through ask_person, empty unless it asked.
	Question string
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
}

// Agent is one agent of a work item, its station and number, with its latest run's status, end and finish.
type Agent struct {
	Station string
	Number  int
	Status  Status
	EndedAt time.Time
	Finish  Finish
}

// Move is where a done run sent its work item: the station and the number of the agent queued there.
type Move struct {
	Station string
	Number  int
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
}

// StationRun is a running run with the factory and station its work item is at, and the station the run is an agent
// of, which differs from Station once the work item has moved on.
type StationRun struct {
	RunningRun
	Factory    string
	Station    string
	RunStation string
	// Waiting is set when the run's agent has asked the person and the run waits for the reply.
	Waiting bool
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
}

// MessageData is a message entry's data: text the agent wrote.
type MessageData struct {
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
