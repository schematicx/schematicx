package workitem

import (
	"context"
	"errors"
	"log/slog"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// StateSetter sets a ticket's state in its tracker; every ticket.Tracker is one.
type StateSetter interface {
	SetState(ctx context.Context, key string, change ticket.StateChange) error
}

// SetTicketState sets w's ticket to change through tickets. Like the Kotlin LabelMirror.move, a failure is logged and
// swallowed, since the tracker only mirrors the store and the next move sets the state again; an error wrapping
// ticket.ErrUnsupported is a state the tracker cannot show and is not logged. A nil tickets, or a work item with no
// ticket, does nothing.
func SetTicketState(ctx context.Context, tickets StateSetter, log *slog.Logger, w factory.WorkItem, change ticket.StateChange) {
	if tickets == nil || w.Ticket == nil {
		return
	}
	err := tickets.SetState(ctx, w.Ticket.Key, change)
	if err == nil || errors.Is(err, ticket.ErrUnsupported) {
		return
	}
	log.Error("set the state of a work item's ticket", "state", change.State, "station", change.To,
		"work_item", w.Ref(), "ticket", w.Ticket.Key, "err", err)
}
