package store

import (
	"context"
	"database/sql"
	"errors"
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

// LatestReviewRequest returns when the latest review request recorded in repo was posted, compared case-insensitively,
// across every hold including ended ones; found is false when repo has none.
func (s *Store) LatestReviewRequest(ctx context.Context, repo string) (at time.Time, found bool, err error) {
	text, err := New(s.reader).LatestReviewRequestOfRepo(ctx, repo)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("latest review request of %s: %w", repo, err)
	}
	at, err = time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("latest review request of %s: parse %q: %w", repo, text, err)
	}
	return at, true, nil
}
