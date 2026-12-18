// Package activity tells what happened to work items across factories: the events of the Activity feed, newest first.
package activity

import (
	"time"

	"github.com/schematicx/schematicx/internal/workitem"
)

// Limit is the most events one answer of the feed holds; older ones are cut.
const Limit = 500

// Kind is what happened. Merged and Need are named for the feed's full set; only Moved and Fail are derived so far.
type Kind string

// The kinds of event, as the client names them.
const (
	Merged Kind = "merged"
	Moved  Kind = "moved"
	Need   Kind = "need"
	Fail   Kind = "fail"
)

// Event is one thing that happened to a work item at At. A Moved event went from Station to To; a Fail event failed
// at Station for Reason.
type Event struct {
	At      time.Time
	Kind    Kind
	Item    workitem.WorkItem
	Station string
	To      string
	Reason  string
}

// Text is the sentence that tells the event, such as "moved from build to review".
func (e Event) Text() string {
	switch e.Kind {
	case Moved:
		return "moved from " + e.Station + " to " + e.To
	case Fail:
		if e.Reason == "" {
			return "failed at " + e.Station
		}
		return "failed at " + e.Station + ": " + e.Reason
	default:
		return string(e.Kind)
	}
}
