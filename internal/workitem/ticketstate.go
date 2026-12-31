package workitem

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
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
	// AddTicketCommentWrite keeps a pending comment of text, about link, on the ticket of the work item
	// letter-number, unless one about link is kept already, and returns the kept write, whatever its status.
	AddTicketCommentWrite(ctx context.Context, letter string, number int, link, text string, at time.Time) (
		factory.TicketWrite, error)
	// MarkTicketWriteSent keeps that the comment write with id is about to be sent.
	MarkTicketWriteSent(ctx context.Context, id int64) error
	// SetTicketCommentDone counts one more try of the comment write with id and keeps it done as commentID.
	SetTicketCommentDone(ctx context.Context, id int64, commentID string) error
}

// SetTicketState sets w's ticket to change through tickets. A Jira ticket's write is kept in writes and tried at once,
// unless RetryTicketWrites is sending writes's writes right now or an earlier state of the ticket is still pending: one
// not tried or that fails stays pending for it, and one whose workflow offers no fitting move is given up with one
// warning, so a later write of the same state that finds it done or given up does nothing. Any other ticket is set as
// the Kotlin LabelMirror.move did: a failure is logged and dropped, since the next move sets the state again.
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
	unlock, locked := trySending(writes)
	defer unlock()
	kept, err := writes.AddTicketStateWrite(ctx, w.Letter, w.Number, change.State, at)
	if err != nil {
		log.Error("keep a write to a work item's ticket; trying it once", "state", change.State, "work_item", w.Ref(),
			"ticket", w.Ticket.Key, "err", err)
		setOnce(ctx, tickets, log, w, change)
		return
	}
	if kept.Status != factory.WritePending || !locked || waitsForEarlierState(ctx, writes, log, kept) {
		return
	}
	tryWrite(ctx, tickets, writes, log, kept, change)
}

// waitsForEarlierState reports whether an earlier state write of w's ticket is still pending: a workflow may offer done
// only from in progress, so w sent first could be given up. A list that cannot be read counts as one.
func waitsForEarlierState(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.TicketWrite) bool {
	pending, err := writes.PendingTicketWrites(ctx, w.Tracker)
	if err != nil {
		log.Error("list the earlier writes to a work item's ticket; trying its write at a later poll", "state", w.State,
			"work_item", factory.Ref(w.Letter, w.Number), "ticket", w.Ticket, "err", err)
		return true
	}
	return slices.ContainsFunc(pending, func(p factory.TicketWrite) bool {
		return p.Kind == factory.TicketStateWrite && p.Ticket == w.Ticket && p.ID < w.ID
	})
}

func setOnce(ctx context.Context, tickets StateSetter, log *slog.Logger, w factory.WorkItem, change ticket.StateChange) {
	err := tickets.SetState(ctx, w.Ticket.Key, change)
	if err == nil || errors.Is(err, ticket.ErrUnsupported) {
		return
	}
	log.Error("set the state of a work item's ticket", "state", change.State, "station", change.To,
		"work_item", w.Ref(), "ticket", w.Ticket.Key, "err", err)
}

// RetryTicketWrites tries the pending writes to tickets of tracker again, the states through tickets and the comments
// through comments, oldest first; a nil comments leaves the comments pending. A ticket whose state still fails keeps
// its later states for a later call, so they reach the tracker in order; a failing comment holds back nothing.
func RetryTicketWrites(ctx context.Context, tickets StateSetter, comments TicketCommenter, writes TicketWrites,
	log *slog.Logger, tracker string,
) error {
	unlock := sending(writes)
	defer unlock()
	pending, err := writes.PendingTicketWrites(ctx, tracker)
	if err != nil {
		return err
	}
	failed := map[string]bool{}
	for _, w := range pending {
		if w.Kind == factory.TicketCommentWrite {
			if comments != nil {
				tryComment(ctx, comments, writes, log, w)
			}
			continue
		}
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

// sendLocks holds a mutex per TicketWrites, so that in one program a write tried at once and RetryTicketWrites never
// both send one write, which for a comment would post it twice.
var (
	sendLocksMu sync.Mutex
	sendLocks   = map[TicketWrites]*sync.Mutex{}
)

func sendLock(writes TicketWrites) *sync.Mutex {
	sendLocksMu.Lock()
	defer sendLocksMu.Unlock()
	lock, ok := sendLocks[writes]
	if !ok {
		lock = &sync.Mutex{}
		sendLocks[writes] = lock
	}
	return lock
}

// sending waits until no other call sends writes's writes and answers the unlock that ends its own turn.
func sending(writes TicketWrites) (unlock func()) {
	lock := sendLock(writes)
	lock.Lock()
	return lock.Unlock
}

// trySending is sending without the wait: it reports whether the turn was free, and its unlock does nothing when not.
func trySending(writes TicketWrites) (unlock func(), locked bool) {
	lock := sendLock(writes)
	if !lock.TryLock() {
		return func() {}, false
	}
	return lock.Unlock, true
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
