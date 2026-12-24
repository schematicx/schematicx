package store

import (
	"context"
	"fmt"
	"time"
)

// AddReviewRequest records that a review request was posted, or tried, at at on repo's PR of the work item held by
// run waitRunID. The rows stay after the hold ends.
func (s *Store) AddReviewRequest(ctx context.Context, waitRunID int64, repo string, at time.Time) error {
	err := New(s.writer).AddReviewRequest(ctx, AddReviewRequestParams{
		WaitRunID: waitRunID, Repo: repo, PostedAt: formatTime(at),
	})
	if err != nil {
		return fmt.Errorf("add review request of run %d: %w", waitRunID, err)
	}
	return nil
}

// ReviewRequests returns when the review requests recorded for the hold of run waitRunID were posted, oldest first.
func (s *Store) ReviewRequests(ctx context.Context, waitRunID int64) ([]time.Time, error) {
	texts, err := New(s.reader).ListReviewRequestsOfRun(ctx, waitRunID)
	if err != nil {
		return nil, fmt.Errorf("list review requests of run %d: %w", waitRunID, err)
	}
	posted, err := parseTimes(texts...)
	if err != nil {
		return nil, fmt.Errorf("list review requests of run %d: %w", waitRunID, err)
	}
	return posted, nil
}
