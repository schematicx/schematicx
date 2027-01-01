package workitem

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// StateSetter sets a ticket's state in its tracker; every ticket.Tracker is one.
type StateSetter interface {
	SetState(ctx context.Context, key string, change ticket.StateChange) error
}

// TicketWrites keeps writes to tickets until their tracker takes them; *sqlite.Store is one.
type TicketWrites interface {
	// AddTicketStateWrite keeps a pending write of state, for the ticket's status at station, to the ticket of the work
	// item letter-number, and returns the kept write, whatever its status. A done write is kept once per work item, and
	// another not when the work item's latest state write is of the same state and station.
	AddTicketStateWrite(ctx context.Context, letter string, number int, state factory.State, station string,
		at time.Time) (factory.TicketWrite, error)
	// PendingTicketWrites returns the pending writes to tickets of tracker, oldest first.
	PendingTicketWrites(ctx context.Context, tracker string) ([]factory.TicketWrite, error)
	// SetTicketWriteOutcome counts one more try of the write with id and keeps status and lastError as its outcome, and
	// nextTry as when a pending one is tried again.
	SetTicketWriteOutcome(ctx context.Context, id int64, status factory.TicketWriteStatus, lastError string,
		nextTry time.Time) error
	// AddTicketCommentWrite keeps a pending comment of text, about link, on the ticket of the work item
	// letter-number, unless one about link is kept already, and returns the kept write, whatever its status.
	AddTicketCommentWrite(ctx context.Context, letter string, number int, link, text string, at time.Time) (
		factory.TicketWrite, error)
	// MarkTicketWriteSent keeps that the comment write with id is about to be sent.
	MarkTicketWriteSent(ctx context.Context, id int64) error
	// SetTicketCommentDone counts one more try of the comment write with id and keeps it done as commentID.
	SetTicketCommentDone(ctx context.Context, id int64, commentID string) error
}

// SetTicketState sets w's ticket to change. A Jira ticket's write is only kept in writes, for RetryTicketWrites to send,
// so the caller never waits for Jira: one that could not be kept is logged and not sent, and a write of the same state
// and station as the latest one does nothing. Any other ticket is set through tickets as the Kotlin LabelMirror.move did: a failure is logged
// and dropped, since the next move sets the state again. An error wrapping ticket.ErrUnsupported is a state the tracker
// cannot show and is not logged. A nil tickets, or a work item with no ticket, does nothing; at is when the write is
// made.
func SetTicketState(ctx context.Context, tickets StateSetter, writes TicketWrites, log *slog.Logger, w factory.WorkItem,
	change ticket.StateChange, at time.Time,
) {
	if tickets == nil || w.Ticket == nil {
		return
	}
	if w.Ticket.Tracker != factory.JiraTracker || writes == nil {
		setOnce(ctx, tickets, log, w, change)
		return
	}
	if _, err := writes.AddTicketStateWrite(ctx, w.Letter, w.Number, change.State, change.To, at); err != nil {
		log.Error("keep a write to a work item's ticket; it is not sent", "state", change.State, "work_item", w.Ref(),
			"ticket", w.Ticket.Key, "err", err)
	}
}

func setOnce(ctx context.Context, tickets StateSetter, log *slog.Logger, w factory.WorkItem, change ticket.StateChange) {
	err := tickets.SetState(ctx, w.Ticket.Key, change)
	if err == nil || errors.Is(err, ticket.ErrUnsupported) {
		return
	}
	log.Error("set the state of a work item's ticket", "state", change.State, "station", change.To,
		"work_item", w.Ref(), "ticket", w.Ticket.Key, "err", err)
}

// RetryTicketWrites sends the pending writes to tickets of tracker that are due by the clock now, the states through
// tickets and the comments through comments, oldest first; a nil comments leaves the comments pending. A write that
// fails stays pending for a later call, and one whose workflow offers no fitting move is given up with one warning. A
// ticket whose state still fails keeps its later states for a later call, so they reach the tracker in order; a failing
// comment holds back nothing. Two calls at a time could post a comment twice.
func RetryTicketWrites(ctx context.Context, tickets StateSetter, comments TicketCommenter, writes TicketWrites,
	log *slog.Logger, tracker string, now func() time.Time,
) error {
	pending, err := writes.PendingTicketWrites(ctx, tracker)
	if err != nil {
		return err
	}
	failed := map[string]bool{}
	for _, w := range pending {
		if w.Kind == factory.TicketCommentWrite {
			if comments != nil && !w.NextTry.After(now()) {
				tryComment(ctx, comments, writes, log, w, now)
			}
			continue
		}
		if w.Kind != factory.TicketStateWrite || failed[w.Ticket] {
			continue
		}
		change := ticket.StateChange{State: w.State, To: w.Station}
		if w.State == factory.Done {
			change.To, change.Reason = ticket.EndStation, ticket.Completed
		}
		if w.NextTry.After(now()) || !tryWrite(ctx, tickets, writes, log, w, change, now) {
			failed[w.Ticket] = true
		}
	}
	return nil
}

// promptTries is how many failures of a write it takes before it waits for its next try, twice as long each time, up to
// maxRetryWait, so that a write Jira keeps refusing, as without a permission, is neither lost nor sent and logged each
// round.
const (
	promptTries  = 5
	maxRetryWait = time.Hour
)

// nextTry is when a write that failed at now, after attempts earlier tries, is tried again.
func nextTry(attempts int, now time.Time) time.Time {
	late := attempts + 1 - promptTries
	if late < 0 {
		return now
	}
	return now.Add(min(2*time.Minute<<min(late, 10), maxRetryWait))
}

// tryWrite sends w as change and keeps its outcome, reporting whether it is no longer pending.
func tryWrite(ctx context.Context, tickets StateSetter, writes TicketWrites, log *slog.Logger, w factory.TicketWrite,
	change ticket.StateChange, now func() time.Time,
) bool {
	log = log.With("state", w.State, "station", w.Station, "work_item", factory.Ref(w.Letter, w.Number),
		"ticket", w.Ticket)
	err := tickets.SetState(ctx, w.Ticket, change)
	status, lastError := factory.WriteDone, ""
	switch {
	case err == nil:
	case errors.Is(err, ticket.ErrNoFittingMove):
		status, lastError = factory.WriteGivenUp, err.Error()
		if noMove := (*ticket.NoFittingMoveError)(nil); errors.As(err, &noMove) {
			log = log.With("wanted", noMove.Wanted, "offered", noMove.Offered)
		}
		log.Warn("leave a work item's ticket where it is: its workflow offers no move to the status wanted", "err", err)
	case errors.Is(err, ticket.ErrUnsupported):
		status, lastError = factory.WriteGivenUp, err.Error()
	default:
		status, lastError = factory.WritePending, err.Error()
		log.Error("set the state of a work item's ticket; trying again later", "err", err)
	}
	if err := writes.SetTicketWriteOutcome(ctx, w.ID, status, lastError, nextTry(w.Attempts, now())); err != nil {
		log.Error("keep the outcome of a write to a work item's ticket", "err", err)
	}
	return status != factory.WritePending
}
