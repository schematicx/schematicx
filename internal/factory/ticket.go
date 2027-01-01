package factory

import "time"

// Ticket is one item of a tracker, such as a GitHub issue.
type Ticket struct {
	// Tracker names the tracker the ticket is in: github or jira.
	Tracker string
	// Key is what people read, unique within Tracker: owner/repo#12 for GitHub, ABC-12 for Jira.
	Key string
	// TrackerID is the tracker's own id of the ticket, GitHub's or Jira's issue id; empty when unknown.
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

// JiraTracker is the Tracker of a Jira ticket.
const JiraTracker = "jira"

// JiraKey is t's key when t is a Jira ticket, such as ABC-12, and empty otherwise. A Jira ticket may be private while
// the repo is not, so what goes on GitHub for it names this key and holds none of its text.
func (t *Ticket) JiraKey() string {
	if t == nil || t.Tracker != JiraTracker {
		return ""
	}
	return t.Key
}
