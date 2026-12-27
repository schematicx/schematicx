// Package ticket holds tickets: the item a work item was admitted from, in a form common to every tracker.
package ticket

import "github.com/schematicx/schematicx/internal/factory"

// Ticket is one item of a tracker, such as a GitHub issue.
type Ticket = factory.Ticket

// State is where a ticket stands, one of ToDo, InProgress and Done.
type State = factory.State

const (
	// ToDo is a ticket nobody works on yet.
	ToDo = factory.ToDo
	// InProgress is a ticket a factory works on.
	InProgress = factory.InProgress
	// Done is a ticket whose work has ended.
	Done = factory.Done
)
