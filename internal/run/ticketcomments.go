package run

import (
	"context"
	"fmt"

	"github.com/schematicx/schematicx/internal/workitem"
)

// commentOnce posts markdown on the ticket with key through tracker as the run's work item's comment of kind, unless
// that same markdown is recorded as posted already, and records it once the tracker took it. A comment the tracker refused is not
// recorded, and problem is the first line of the tracker's error; err is a failing store.
func (s ToolSet) commentOnce(ctx context.Context, tracker TicketTracker, key, kind, markdown string) (
	problem string, err error,
) {
	// Held from the lookup to the record, so an overlapping request cannot post the same comment again; the key is apart
	// from the work item's own lock, which is never held while a tracker is reached.
	unlock := s.runner.lockRef("ticket comment " + workitem.Ref(s.run.Letter, s.run.Number) + " " + key)
	defer unlock()
	posted, err := s.runner.Store.TicketCommentPosted(ctx, s.run.ID, key, kind, markdown)
	if err != nil {
		return "", err
	}
	if posted {
		return "", nil
	}
	if err := tracker.Comment(ctx, key, markdown); err != nil {
		return firstLine(err.Error(), err), nil
	}
	if err := s.runner.Store.RecordTicketComment(ctx, s.run.ID, key, kind, markdown, s.runner.now()); err != nil {
		return "", fmt.Errorf("posted the %s comment on %s: %w", kind, key, err)
	}
	return "", nil
}
