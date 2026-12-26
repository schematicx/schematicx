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
}
