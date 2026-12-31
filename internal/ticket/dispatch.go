package ticket

import (
	"context"

	"github.com/schematicx/schematicx/internal/factory"
)

// Route sends the keys Owns reports to Tracker.
type Route struct {
	Owns    func(key string) bool
	Tracker Tracker
}

// Dispatch is a Tracker that sends each call about a key to the tracker of the first route that owns the key, and
// every other call to Default: Started and List, which name a repo, always go to Default.
type Dispatch struct {
	Default Tracker
	Routes  []Route
}

var _ Tracker = Dispatch{}

func (d Dispatch) of(key string) Tracker {
	for _, r := range d.Routes {
		if r.Owns(key) {
			return r.Tracker
		}
	}
	return d.Default
}

// Started is Default's.
func (d Dispatch) Started(ctx context.Context, repo, signal string) ([]factory.Ticket, error) {
	return d.Default.Started(ctx, repo, signal)
}

// Read is the key's tracker's.
func (d Dispatch) Read(ctx context.Context, key string) (factory.Ticket, error) {
	return d.of(key).Read(ctx, key)
}

// StartedBy is the key's tracker's.
func (d Dispatch) StartedBy(ctx context.Context, key string) (map[string]string, error) {
	return d.of(key).StartedBy(ctx, key)
}

// SetState is the key's tracker's.
func (d Dispatch) SetState(ctx context.Context, key string, change StateChange) error {
	return d.of(key).SetState(ctx, key, change)
}

// Newest is the parent key's tracker's.
func (d Dispatch) Newest(ctx context.Context, parentKey string) (string, error) {
	return d.of(parentKey).Newest(ctx, parentKey)
}

// CreateSubTask is the parent key's tracker's.
func (d Dispatch) CreateSubTask(ctx context.Context, parentKey string, in NewSubTask) (factory.Ticket, error) {
	return d.of(parentKey).CreateSubTask(ctx, parentKey, in)
}

// LinkSubTask is the parent key's tracker's.
func (d Dispatch) LinkSubTask(ctx context.Context, parentKey, key string, blockedBy []string) error {
	return d.of(parentKey).LinkSubTask(ctx, parentKey, key, blockedBy)
}

// SubTasks is the parent key's tracker's.
func (d Dispatch) SubTasks(ctx context.Context, parentKey string) ([]factory.Ticket, error) {
	return d.of(parentKey).SubTasks(ctx, parentKey)
}

// Blockers is the key's tracker's.
func (d Dispatch) Blockers(ctx context.Context, key string) ([]factory.Ticket, error) {
	return d.of(key).Blockers(ctx, key)
}

// AddLabel is the key's tracker's.
func (d Dispatch) AddLabel(ctx context.Context, key, label string) error {
	return d.of(key).AddLabel(ctx, key, label)
}

// List is Default's.
func (d Dispatch) List(ctx context.Context, repo string, query ListQuery) ([]factory.Ticket, error) {
	return d.Default.List(ctx, repo, query)
}

// Comment is the key's tracker's.
func (d Dispatch) Comment(ctx context.Context, key, markdown string) error {
	return d.of(key).Comment(ctx, key, markdown)
}
