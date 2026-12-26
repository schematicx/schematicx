package store

import (
	"context"
	"fmt"
	"time"
)

// TicketCommentPosted reports whether a comment of kind on the ticket with key is recorded as posted for run runID's
// work item.
func (s *Store) TicketCommentPosted(ctx context.Context, runID int64, key, kind string) (bool, error) {
	posted, err := New(s.reader).TicketCommentPosted(ctx, TicketCommentPostedParams{
		TicketKey: key, Kind: kind, RunID: runID,
	})
	if err != nil {
		return false, fmt.Errorf("read the %s comment on %s for run %d: %w", kind, key, runID, err)
	}
	return posted, nil
}

// RecordTicketComment records a comment of kind on the ticket with key as posted at at for run runID's work item. One
// already recorded is kept as it is.
func (s *Store) RecordTicketComment(ctx context.Context, runID int64, key, kind string, at time.Time) error {
	err := New(s.writer).RecordTicketComment(ctx, RecordTicketCommentParams{
		TicketKey: key, Kind: kind, PostedAt: formatTime(at), RunID: runID,
	})
	if err != nil {
		return fmt.Errorf("record the %s comment on %s for run %d: %w", kind, key, runID, err)
	}
	return nil
}
