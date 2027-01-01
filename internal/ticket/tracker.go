// Package ticket reads and changes tickets in the trackers they are kept in, such as GitHub's issues.
package ticket

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
)

// ErrUnsupported is wrapped by the error of an operation the tracker cannot do; the engine goes on without it.
var ErrUnsupported = errors.New("the tracker does not support this")

// ErrNoSubTasks is wrapped by the error of CreateSubTask for a parent that can never get sub-tasks, though others of its
// tracker can; the error says why.
var ErrNoSubTasks = errors.New("the ticket cannot get sub-tasks")

// ErrNoFittingMove is wrapped by the error of SetState when the tracker's workflow offers the ticket no move to the
// state that it can make by itself, such as one that asks for a field.
var ErrNoFittingMove = errors.New("the tracker offers no fitting move to the state")

// ErrNoStatusNamed is wrapped by the error of SetState for a sub-task whose project names no status for how its part
// ended, which is left where it is.
var ErrNoStatusNamed = errors.New("its project names no status for it")

// NoFittingMoveError is an error wrapping ErrNoFittingMove for a ticket whose workflow offers no move, that asks for no
// field, to the status wanted from where the ticket is.
type NoFittingMoveError struct {
	Ticket string
	// Wanted is the status the ticket was to go to, and Offered the statuses its workflow offered moves to.
	Wanted  string
	Offered []string
	// Refusals are the tracker's refusals of the moves that were tried, nil for none.
	Refusals error
}

func (e *NoFittingMoveError) Error() string {
	offered := "none"
	if len(e.Offered) > 0 {
		offered = strings.Join(e.Offered, ", ")
	}
	msg := fmt.Sprintf("move %s to %s: its workflow offers no move there that asks for no field (offered: %s)", e.Ticket,
		e.Wanted, offered)
	if e.Refusals != nil {
		msg += ": " + e.Refusals.Error()
	}
	return msg
}

// Is reports whether target is ErrNoFittingMove.
func (e *NoFittingMoveError) Is(target error) bool { return target == ErrNoFittingMove }

func (e *NoFittingMoveError) Unwrap() error { return e.Refusals }

// ErrMovedOn is wrapped by the error of StartedBy for a ticket that no longer is as Started listed it, such as one done
// or moved to another key since; a later listing shows it as it is.
var ErrMovedOn = errors.New("the ticket changed since it was listed")

// ErrTicketClosed is wrapped by the error of LinkSubTask, and of CreateSubTask for a ticket an earlier attempt created,
// when the ticket is closed, which is not linked.
var ErrTicketClosed = errors.New("the ticket is closed")

// ErrMayExist is wrapped by the error of CreateSubTask for a ticket whose creation's answer was lost and that the
// tracker does not show: it may still appear, so a retry passes the same Attempt with MayExist.
var ErrMayExist = errors.New("the tracker may have created the ticket")

// Tracker is a place tickets are kept in, such as GitHub's issues.
type Tracker interface {
	// Started returns the tickets of repo that are not done and carry the start signal, such as GitHub's factory:<key>
	// label. A listing may miss a very recent change, so a ticket left out of one is looked for again in the next.
	Started(ctx context.Context, repo, signal string) ([]factory.Ticket, error)
	// Read returns the ticket with key as the tracker has it now.
	Read(ctx context.Context, key string) (factory.Ticket, error)
	// StartedBy returns, per start signal of the ticket with key, the tracker's name of whoever last gave it.
	StartedBy(ctx context.Context, key string) (map[string]string, error)
	// SetState sets the ticket with key to change.State, showing the move of its work item the tracker's own way. A
	// tracker answers an error wrapping ErrUnsupported for a state it cannot show, and one wrapping ErrNoStatusNamed for
	// a sub-task whose project names no status for change.
	SetState(ctx context.Context, key string, change StateChange) error
	// Newest returns a key that every sub-task of the ticket with parentKey created from now on is newer than, for
	// NewSubTask's After; "" when the tracker has none.
	Newest(ctx context.Context, parentKey string) (string, error)
	// CreateSubTask creates a sub-task of the ticket with parentKey and answers it, to do. A tracker that cannot create
	// sub-tasks answers an error wrapping ErrUnsupported, and one that cannot for this parent ErrNoSubTasks. A sub-task created but not marked blocked by one of its
	// blockers answers it with a *BlockerError; one created but not made a sub-task answers it with another error. One
	// the tracker may have created, but does not show, answers no ticket and an error wrapping ErrMayExist; one
	// it shows closed answers it, not made a sub-task, with an error wrapping ErrTicketClosed.
	CreateSubTask(ctx context.Context, parentKey string, in NewSubTask) (factory.Ticket, error)
	// LinkSubTask makes the existing ticket with key a sub-task of the ticket with parentKey, marked blocked by each of
	// blockedBy it is not marked blocked by yet. A tracker that cannot link sub-tasks answers an error wrapping
	// ErrUnsupported. A closed ticket is not linked and answers an error wrapping ErrTicketClosed. A sub-task linked
	// but not marked blocked by one of its blockers answers a *BlockerError.
	LinkSubTask(ctx context.Context, parentKey, key string, blockedBy []string) error
	// SubTasks returns the sub-tasks of the ticket with parentKey in the tracker's order.
	SubTasks(ctx context.Context, parentKey string) ([]factory.Ticket, error)
	// Blockers returns the tickets the ticket with key is marked blocked by, open and closed, each with its Key and
	// State. A tracker that cannot read blockers answers an error wrapping ErrUnsupported.
	Blockers(ctx context.Context, key string) ([]factory.Ticket, error)
	// AddLabel puts label on the ticket with key; a ticket carrying it already keeps it once. A tracker without labels
	// answers an error wrapping ErrUnsupported.
	AddLabel(ctx context.Context, key, label string) error
	// List returns up to query.Limit tickets of repo in query.States carrying query.Label when it is not "", newest
	// first. A tracker that cannot list tickets answers an error wrapping ErrUnsupported. A listing may miss a very
	// recent change.
	List(ctx context.Context, repo string, query ListQuery) ([]factory.Ticket, error)
	// Comment posts markdown as a comment on the ticket with key, converted to the tracker's own format. A tracker may
	// post a retried comment again, so the engine keeps its own record of what it posted.
	Comment(ctx context.Context, key, markdown string) error
}

// ListQuery picks the tickets List answers.
type ListQuery struct {
	States StateFilter
	// Label, when not "", picks only the tickets carrying it.
	Label string
	// Limit is the most tickets answered.
	Limit int
}

// StateFilter picks tickets by their state, one of NotDone, DoneOnly and AnyState.
type StateFilter string

const (
	// NotDone picks the tickets to do or in progress.
	NotDone StateFilter = "not_done"
	// DoneOnly picks the tickets done.
	DoneOnly StateFilter = "done"
	// AnyState picks tickets in every state.
	AnyState StateFilter = "any"
)

// Picks reports whether f picks a ticket in state.
func (f StateFilter) Picks(state factory.State) bool {
	switch f {
	case NotDone:
		return state != factory.Done
	case DoneOnly:
		return state == factory.Done
	case AnyState:
		return true
	}
	return false
}

// NewSubTask is a sub-task to be created.
type NewSubTask struct {
	Title string
	// Text is Markdown, which the tracker converts to its own format.
	Text string
	// BlockedBy are the keys of the sub-tasks of the same parent this one waits for.
	BlockedBy []string
	// Attempt is a random id kept in the created ticket's text, by which it is found when the answer to creating it is
	// lost; without one it is not looked for.
	Attempt string
	// After is what Newest answered before the first call with Attempt, so the look for the ticket ends there; "" lets it
	// go on through every ticket.
	After string
	// MayExist tells that an earlier call with the same Attempt may have created the ticket, so it is looked for first. A
	// tracker that cannot rule out that it still appears creates none, and answers an error wrapping ErrMayExist.
	MayExist bool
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
	State factory.State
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
	// SubTask tells that the ticket is a sub-task set done for its part: merged with Completed, skipped with NotPlanned.
	SubTask bool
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
