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
	// AddTicketStateWrite keeps a pending write of state to the ticket of the work item letter-number, unless one for
	// that state is kept already, and returns the kept write, whatever its status.
	AddTicketStateWrite(ctx context.Context, letter string, number int, state factory.State, at time.Time) (
		factory.TicketWrite, error)
	// PendingTicketWrites returns the pending writes to tickets of tracker, oldest first.
	PendingTicketWrites(ctx context.Context, tracker string) ([]factory.TicketWrite, error)
	// SetTicketWriteOutcome counts one more try of the write with id and keeps status and lastError as its outcome.
	SetTicketWriteOutcome(ctx context.Context, id int64, status factory.TicketWriteStatus, lastError string) error
}

// SetTicketState sets w's ticket to change through tickets. A Jira ticket's write is kept in writes and tried at once:
// one that fails stays pending for RetryTicketWrites, and one whose workflow offers no fitting move is given up with
// one warning, so a later write of the same state that finds it done or given up does nothing. Any other ticket is
// set as the Kotlin LabelMirror.move did: a failure is logged and dropped, since the next move sets the state again.
// An error wrapping ticket.ErrUnsupported is a state the tracker cannot show and is not logged. A nil tickets, or a
// work item with no ticket, does nothing; at is when the write is made.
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
	kept, err := writes.AddTicketStateWrite(ctx, w.Letter, w.Number, change.State, at)
	if err != nil {
		log.Error("keep a write to a work item's ticket; trying it once", "state", change.State, "work_item", w.Ref(),
			"ticket", w.Ticket.Key, "err", err)
		setOnce(ctx, tickets, log, w, change)
		return
	}
	if kept.Status != factory.WritePending {
		return
	}
	tryWrite(ctx, tickets, writes, log, kept, change)
}

func setOnce(ctx context.Context, tickets StateSetter, log *slog.Logger, w factory.WorkItem, change ticket.StateChange) {
	err := tickets.SetState(ctx, w.Ticket.Key, change)
	if err == nil || errors.Is(err, ticket.ErrUnsupported) {
		return
	}
	log.Error("set the state of a work item's ticket", "state", change.State, "station", change.To,
		"work_item", w.Ref(), "ticket", w.Ticket.Key, "err", err)
}

// RetryTicketWrites tries the pending writes to tickets of tracker again through tickets, oldest first. A ticket whose
// write still fails keeps its later writes for a later call, so each ticket's writes reach the tracker in order.
func RetryTicketWrites(ctx context.Context, tickets StateSetter, writes TicketWrites, log *slog.Logger,
	tracker string,
) error {
	pending, err := writes.PendingTicketWrites(ctx, tracker)
	if err != nil {
		return err
	}
	failed := map[string]bool{}
	for _, w := range pending {
		if w.Kind != factory.TicketStateWrite || failed[w.Ticket] {
			continue
		}
		change := ticket.StateChange{State: w.State}
		if w.State == factory.Done {
			change.Reason = ticket.Completed
		}
		if !tryWrite(ctx, tickets, writes, log, w, change) {
			failed[w.Ticket] = true
		}
	}
	return nil
}

// tryWrite sends w as change and keeps its outcome, reporting whether it is no longer pending.
func tryWrite(ctx context.Context, tickets StateSetter, writes TicketWrites, log *slog.Logger, w factory.TicketWrite,
	change ticket.StateChange,
) bool {
	log = log.With("state", w.State, "work_item", factory.Ref(w.Letter, w.Number), "ticket", w.Ticket)
	err := tickets.SetState(ctx, w.Ticket, change)
	status, lastError := factory.WriteDone, ""
	switch {
	case err == nil:
	case errors.Is(err, ticket.ErrNoFittingMove):
		status, lastError = factory.WriteGivenUp, err.Error()
		log.Warn("leave a work item's ticket where it is: its workflow offers no fitting move", "err", err)
	case errors.Is(err, ticket.ErrUnsupported):
		status, lastError = factory.WriteGivenUp, err.Error()
	default:
		status, lastError = factory.WritePending, err.Error()
		log.Error("set the state of a work item's ticket; trying again at a later poll", "err", err)
	}
	if err := writes.SetTicketWriteOutcome(ctx, w.ID, status, lastError); err != nil {
		log.Error("keep the outcome of a write to a work item's ticket", "err", err)
	}
	return status != factory.WritePending
}
