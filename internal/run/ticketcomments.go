package run

import (
	"context"
	"fmt"
)

// commentOnce posts markdown on the ticket with key through tracker as the run's work item's comment of kind, unless
// that same markdown is recorded as posted already, and records it once the tracker took it. A comment the tracker refused is not
// recorded, and problem is the first line of the tracker's error; err is a failing store.
func (s ToolSet) commentOnce(ctx context.Context, tracker TicketTracker, key, kind, markdown string) (
	problem string, err error,
) {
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
