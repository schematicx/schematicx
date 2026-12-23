// Package activity tells what happened to work items across factories: the events of the Activity feed, newest first.
package activity

import (
	"strconv"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Limit is the most events one answer of the feed holds; older ones are cut.
const Limit = 500

// Kind is what happened.
type Kind string

// The kinds of event, as the client names them.
const (
	Merged Kind = "merged"
	Moved  Kind = "moved"
	Need   Kind = "need"
	Fail   Kind = "fail"
)

// Event is one thing that happened to a work item at At. A Moved event went from Station to To; a Fail event failed
// at Station for Reason; a Merged event merged pull request PR. A Need event is either an agent at Station asking
// Question, or the work item held at the wait station Station until WaitFor, a waits_for value, happens.
type Event struct {
	At       time.Time
	Kind     Kind
	Item     workitem.WorkItem
	Station  string
	To       string
	Reason   string
	PR       int
	Question string
	WaitFor  string
}

// Text is the sentence that tells the event, such as "moved from build to review"; a question is told by its first
// line.
func (e Event) Text() string {
	switch e.Kind {
	case Moved:
		return "moved from " + e.Station + " to " + e.To
	case Fail:
		if e.Reason == "" {
			return "failed at " + e.Station
		}
		// A reason can hold a tool's stderr over several lines; the feed tells it on one.
		return "failed at " + e.Station + ": " + strings.Join(strings.Fields(e.Reason), " ")
	case Merged:
		return "merged PR #" + strconv.Itoa(e.PR)
	case Need:
		if e.WaitFor != "" {
			return "waits at " + e.Station + " for " + waitedFor(e.WaitFor)
		}
		first, _, _ := strings.Cut(e.Question, "\n")
		return strings.TrimSpace(first)
	default:
		return string(e.Kind)
	}
}

func waitedFor(waitFor string) string {
	switch waitFor {
	case run.WaitPRMerged:
		return "its PR to be merged"
	case run.WaitPersonApproval:
		return "your approval of its PR"
	case run.WaitPersonReply:
		return "your reply on its PR"
	case run.WaitGitHubApprovals:
		return "the approvals its PR needs on GitHub"
	default:
		return waitFor
	}
}
