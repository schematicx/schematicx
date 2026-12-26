// Package ticket holds tickets: the item a work item was admitted from, in a form common to every tracker.
package ticket

import "time"

// Ticket is one item of a tracker, such as a GitHub issue.
type Ticket struct {
	// Tracker names the tracker the ticket is in: github.
	Tracker string
	// Key is what people read, unique within Tracker: owner/repo#12 for GitHub.
	Key string
	// TrackerID is the tracker's own id of the ticket, GitHub's issue id; empty when unknown.
	TrackerID string
	// URL is where a person opens the ticket.
	URL string
	// Title is the ticket's title as the tracker gave it.
	Title string
	// Text is the ticket's text as the tracker gave it.
	Text string
	// Author is the tracker's name of whoever opened the ticket.
	Author string
	// CreatedAt is when the ticket was opened.
	CreatedAt time.Time
	// State is where the ticket stands.
	State State
	// Labels are the tracker's labels on the ticket, which carry its start signals; a stored ticket keeps none.
	Labels []string
}

// State is where a ticket stands, one of ToDo, InProgress and Done.
type State string

const (
	// ToDo is a ticket nobody works on yet.
	ToDo State = "to_do"
	// InProgress is a ticket a factory works on.
	InProgress State = "in_progress"
	// Done is a ticket whose work has ended.
	Done State = "done"
)
