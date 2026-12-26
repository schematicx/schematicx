package ticket

import (
	"context"
	"errors"
)

// ErrUnsupported is wrapped by the error of an operation the tracker cannot do; the engine goes on without it.
var ErrUnsupported = errors.New("the tracker does not support this")

// Tracker is a place tickets are kept in, such as GitHub's issues.
type Tracker interface {
	// Started returns the tickets of repo that are not done and carry the start signal, such as GitHub's factory:<key>
	// label. A listing may miss a very recent change, so a ticket left out of one is looked for again in the next.
	Started(ctx context.Context, repo, signal string) ([]Ticket, error)
	// Read returns the ticket with key as the tracker has it now.
	Read(ctx context.Context, key string) (Ticket, error)
	// StartedBy returns, per start signal of the ticket with key, the tracker's name of whoever last gave it.
	StartedBy(ctx context.Context, key string) (map[string]string, error)
	// SetState sets the ticket with key to change.State, showing the move of its work item the tracker's own way. A
	// tracker answers an error wrapping ErrUnsupported for a state it cannot show.
	SetState(ctx context.Context, key string, change StateChange) error
	// CreateSubTask creates a sub-task of the ticket with parentKey and answers it, to do. A tracker that cannot create
	// sub-tasks answers an error wrapping ErrUnsupported. A sub-task created but not marked blocked by one of its
	// blockers answers it with a *BlockerError; one created but not made a sub-task answers it with another error.
	CreateSubTask(ctx context.Context, parentKey string, in NewSubTask) (Ticket, error)
	// SubTasks returns the sub-tasks of the ticket with parentKey in the tracker's order.
	SubTasks(ctx context.Context, parentKey string) ([]Ticket, error)
	// Comment posts markdown as a comment on the ticket with key, converted to the tracker's own format. A tracker may
	// post a retried comment again, so the engine keeps its own record of what it posted.
	Comment(ctx context.Context, key, markdown string) error
}

// NewSubTask is a sub-task to be created.
type NewSubTask struct {
	Title string
	// Text is Markdown, which the tracker converts to its own format.
	Text string
	// BlockedBy are the keys of the sub-tasks of the same parent this one waits for.
	BlockedBy []string
}

// BlockerError is why a sub-task was created without being marked blocked by the sub-task with key Blocker.
type BlockerError struct {
	Blocker string
	Err     error
}

func (e *BlockerError) Error() string {
	return "mark the sub-task blocked by " + e.Blocker + ": " + e.Err.Error()
}

func (e *BlockerError) Unwrap() error { return e.Err }

// StateChange is the state a ticket is set to, with the move of its work item that brought it there.
type StateChange struct {
	// State is the state the ticket is set to.
	State State
	// Factory is the key of the work item's factory.
	Factory string
	// From is the station the work item moved from, "" when it was just admitted or did not move.
	From string
	// To is the station the work item moved to, EndStation when it ended, "" when it did not move.
	To string
	// Trigger is the start signal that admitted the work item, to be taken off the ticket; "" takes none off.
	Trigger string
	// Reason is why a ticket set to Done is done.
	Reason DoneReason
}

// EndStation is the station a work item moves to when its way through its factory ends.
const EndStation = "end"

// DoneReason is why a ticket is done, one of Completed and NotPlanned.
type DoneReason string

const (
	// Completed is a ticket whose work was done.
	Completed DoneReason = "completed"
	// NotPlanned is a ticket whose work will not be done.
	NotPlanned DoneReason = "not_planned"
)
