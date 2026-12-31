package factory

import (
	"encoding/json"
	"time"
)

// The actions a history entry records.
const (
	ActionRetried        = "retried"
	ActionRefreshedIssue = "refreshed issue"
	ActionReplied        = "replied"
	ActionStoppedRun     = "stopped run"
	ActionEndedWorkItem  = "ended work item"
	ActionGrantedRound   = "granted review round"
	ActionAcceptedHead   = "accepted head"
	ActionSetRepo        = "set repo"
)

// HistoryEntry is one change a connection made to a work item through a factory write tool: when, the connection's
// name, the action, the reason the caller gave, and the action's own detail as a JSON object.
type HistoryEntry struct {
	At         time.Time
	Connection string
	Action     string
	Reason     string
	Detail     json.RawMessage
}

// Text is the entry as one line: "via <connection>: <action> — <reason>".
func (h HistoryEntry) Text() string {
	return "via " + h.Connection + ": " + h.Action + " — " + h.Reason
}
