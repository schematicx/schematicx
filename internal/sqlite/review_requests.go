package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// AddReviewRequest records that request was posted, or tried, on the PR of the work item held by run waitRunID, or
// answers factory.ErrHoldEnded when the hold that began at request.HeldAt has ended. The rows stay after the hold ends.
func (s *Store) AddReviewRequest(ctx context.Context, waitRunID int64, request factory.ReviewRequestPost) error {
	added, err := New(s.writer).AddReviewRequest(ctx, AddReviewRequestParams{
		WaitRunID: waitRunID, Repo: request.Repo, PostedAt: formatPreciseTime(request.At), Reviewer: request.Reviewer,
		Tries: int64(request.Tries), EverySeconds: everySeconds(request.Every),
		HeldAt: sql.NullString{String: formatPreciseTime(request.HeldAt), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("add review request of run %d: %w", waitRunID, err)
	}
	if added == 0 {
		return fmt.Errorf("add review request of run %d: %w", waitRunID, factory.ErrHoldEnded)
	}
	return nil
}

// SetReviewLimits sets the tries and interval of the latest review request of run waitRunID's hold.
func (s *Store) SetReviewLimits(ctx context.Context, waitRunID int64, tries int, every time.Duration) error {
	err := New(s.writer).SetReviewRequestLimits(ctx, SetReviewRequestLimitsParams{
		WaitRunID: waitRunID, Tries: int64(tries), EverySeconds: everySeconds(every),
	})
	if err != nil {
		return fmt.Errorf("set review limits of run %d: %w", waitRunID, err)
	}
	return nil
}

// everySeconds is every in whole seconds, rounded up so an interval read back is never shorter than the one named.
func everySeconds(every time.Duration) int64 {
	return int64((every + time.Second - 1) / time.Second)
}

// AddReviewerVerdict records that reviewer was seen at at to have given a verdict on head of the PR of the work item
// held by run waitRunID, one per head: a later verdict on the same head, by another reviewer too, takes its place.
func (s *Store) AddReviewerVerdict(ctx context.Context, waitRunID int64, reviewer, head string, at time.Time) error {
	err := New(s.writer).AddReviewerVerdict(ctx, AddReviewerVerdictParams{
		WaitRunID: waitRunID, Reviewer: reviewer, HeadSha: head, SeenAt: formatPreciseTime(at),
	})
	if err != nil {
		return fmt.Errorf("add reviewer verdict of run %d: %w", waitRunID, err)
	}
	return nil
}

// SetReviewHead records head as the head of the PR of the work item held by run waitRunID, the head a verdict counts on.
func (s *Store) SetReviewHead(ctx context.Context, waitRunID int64, head string) error {
	err := New(s.writer).SetReviewHead(ctx, SetReviewHeadParams{
		WaitRunID: sql.NullInt64{Int64: waitRunID, Valid: true}, HeadSha: sql.NullString{String: head, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("set review head of run %d: %w", waitRunID, err)
	}
	return nil
}

// ReviewAskings returns the ReviewAsking of each run in waitRunIDs whose hold got a review request.
func (s *Store) ReviewAskings(ctx context.Context, waitRunIDs []int64) (map[int64]factory.ReviewAsking, error) {
	return reviewAskings(ctx, New(s.reader), waitRunIDs)
}

func reviewAskings(ctx context.Context, q *Queries, waitRunIDs []int64) (map[int64]factory.ReviewAsking, error) {
	askings := make(map[int64]factory.ReviewAsking, len(waitRunIDs))
	if len(waitRunIDs) == 0 {
		return askings, nil
	}
	rows, err := q.ListReviewAskingOfHolds(ctx, waitRunIDs)
	if err != nil {
		return nil, fmt.Errorf("list review askings: %w", err)
	}
	for _, row := range rows {
		last, err := time.Parse(time.RFC3339, row.PostedAt)
		if err != nil {
			return nil, fmt.Errorf("list review askings: run %d: parse %q: %w", row.WaitRunID, row.PostedAt, err)
		}
		askings[row.WaitRunID] = factory.ReviewAsking{
			Reviewer: row.Reviewer, Asked: int(row.Asked), Tries: int(row.Tries),
			Every: time.Duration(row.EverySeconds) * time.Second, LastAsked: last, Head: row.ReviewHead, Reviewed: row.Reviewed,
		}
	}
	return askings, nil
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

// formatPreciseTime keeps nanoseconds at a fixed width, so the texts order as the times do.
func formatPreciseTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}
