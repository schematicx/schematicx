package factory

import "time"

// TicketWrite is a write to a work item's ticket in its tracker, kept until the tracker takes it or it is given up.
type TicketWrite struct {
	ID int64
	// Letter and Number name the work item whose ticket is written.
	Letter string
	Number int
	// Tracker and Ticket are the ticket's tracker and key, such as jira and ABC-12.
	Tracker string
	Ticket  string
	Kind    TicketWriteKind
	// State is what a state write sets the ticket to, and Station the station its work item arrived at, whose status an
	// in progress write moves the ticket to.
	State   State
	Station string
	// Text is what a comment says, as Markdown.
	Text string
	// Link is what a comment is about, such as its PR's URL; a work item has one comment per link, found by it on the
	// ticket when the tracker's answer to it was lost.
	Link      string
	CreatedAt time.Time
	Status    TicketWriteStatus
	// Attempts counts the tries that got an answer or failed; LastError is the latest failure's, "" for none.
	Attempts  int
	LastError string
	// NextTry is when a pending write is tried again, the zero time for at once.
	NextTry time.Time
	// Sent and TrackerCommentID are whether and as which comment the tracker took a comment.
	Sent             bool
	TrackerCommentID string
}

// TicketWriteKind is what a TicketWrite does to the ticket.
type TicketWriteKind string

const (
	// TicketStateWrite sets the ticket's state.
	TicketStateWrite TicketWriteKind = "state"
	// TicketCommentWrite comments on the ticket.
	TicketCommentWrite TicketWriteKind = "comment"
)

// TicketWriteStatus is where a TicketWrite stands.
type TicketWriteStatus string

const (
	// WritePending is a write the tracker has not taken yet; it is tried again.
	WritePending TicketWriteStatus = "pending"
	// WriteDone is a write the tracker took.
	WriteDone TicketWriteStatus = "done"
	// WriteGivenUp is a write the tracker can never take, such as a state its workflow has no move to.
	WriteGivenUp TicketWriteStatus = "given_up"
)

// TicketPullRequest is a work item's PR whose ticket lacks a write about it.
type TicketPullRequest struct {
	// Letter and Number name the work item.
	Letter string
	Number int
	Repo   string
	PR     int
	URL    string
	// NeedsComment is whether no comment with the PR's link was ever kept.
	NeedsComment bool
	// NeedsDone is whether the work item ended, no move to done was ever kept and the PR is due to be read for its merge.
	NeedsDone bool
}
