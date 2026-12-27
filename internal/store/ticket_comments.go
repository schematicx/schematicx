package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"
)

// TicketCommentPosted reports whether the comment of kind with markdown on the ticket with key is recorded as posted
// and not settled for run runID's work item. Another markdown of the same kind is another comment.
func (s *Store) TicketCommentPosted(ctx context.Context, runID int64, key, kind, markdown string) (bool, error) {
	posted, err := New(s.reader).TicketCommentPosted(ctx, TicketCommentPostedParams{
		TicketKey: key, Kind: kind, MarkdownSha256: markdownSHA256(markdown), RunID: runID,
	})
	if err != nil {
		return false, fmt.Errorf("read the %s comment on %s for run %d: %w", kind, key, runID, err)
	}
	return posted, nil
}

// RecordTicketComment records the comment of kind with markdown on the ticket with key as posted at at for run runID's
// work item. One already recorded is kept as it is.
func (s *Store) RecordTicketComment(ctx context.Context, runID int64, key, kind, markdown string, at time.Time) error {
	err := New(s.writer).RecordTicketComment(ctx, RecordTicketCommentParams{
		TicketKey: key, Kind: kind, MarkdownSha256: markdownSHA256(markdown), PostedAt: formatTime(at), RunID: runID,
	})
	if err != nil {
		return fmt.Errorf("record the %s comment on %s for run %d: %w", kind, key, runID, err)
	}
	return nil
}

// SettleTicketComment marks the posted comment of kind with markdown on the ticket with key as settled at at for run
// runID's work item, so the same comment posted again is a new post.
func (s *Store) SettleTicketComment(ctx context.Context, runID int64, key, kind, markdown string, at time.Time) error {
	err := New(s.writer).SettleTicketComment(ctx, SettleTicketCommentParams{
		TicketKey: key, Kind: kind, MarkdownSha256: markdownSHA256(markdown), SettledAt: sql.NullString{String: formatTime(at), Valid: true}, RunID: runID,
	})
	if err != nil {
		return fmt.Errorf("settle the %s comment on %s for run %d: %w", kind, key, runID, err)
	}
	return nil
}

func markdownSHA256(markdown string) string {
	sum := sha256.Sum256([]byte(markdown))
	return hex.EncodeToString(sum[:])
}
