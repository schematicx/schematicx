package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

// ReviewedHead returns the PR head commit run runID's passing review approved, "" for any other run; an unknown run
// answers ErrNotFound.
func (s *Store) ReviewedHead(ctx context.Context, runID int64) (string, error) {
	head, err := New(s.reader).RunReviewedHead(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read reviewed head of run %d: %w", runID, err)
	}
	return head, nil
}

// SetReadHead stores head as the commit run runID last read; an unknown run answers ErrNotFound.
func (s *Store) SetReadHead(ctx context.Context, runID int64, head string) error {
	n, err := New(s.writer).SetRunReadHead(ctx, SetRunReadHeadParams{ReadHead: head, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set read head of run %d: %w", runID, err)
	}
	return nil
}

// ReadHead returns the commit run runID last read, "" while it has read none; an unknown run answers
// ErrNotFound.
func (s *Store) ReadHead(ctx context.Context, runID int64) (string, error) {
	head, err := New(s.reader).RunReadHead(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read read head of run %d: %w", runID, err)
	}
	return head, nil
}

// SaveRunReview stores review as one run runID posted, or is about to post when its ReviewID is 0, replacing what the
// run stored on the same commit.
func (s *Store) SaveRunReview(ctx context.Context, runID int64, review run.PostedReview) error {
	err := New(s.writer).SaveRunReview(ctx, SaveRunReviewParams{
		RunID: runID, Identity: review.Identity, Login: review.Login, Verdict: review.Verdict, CommitSha: review.Commit,
		ReviewID: review.ReviewID, Url: review.URL, CreatedAt: formatTime(review.At),
	})
	if err != nil {
		return fmt.Errorf("save review of run %d on %s: %w", runID, review.Commit, err)
	}
	return nil
}

// KeepRunReview stores review, which GitHub holds, as one run runID posted, and adds e to the run in the same change,
// returning e's seq. When either fails neither is kept, so the review stays one whose posting is still to be found.
func (s *Store) KeepRunReview(ctx context.Context, runID int64, review run.PostedReview, e factory.Entry) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("keep review of run %d on %s: %w", runID, review.Commit, err)
	}
	err = New(tx).SaveRunReview(ctx, SaveRunReviewParams{
		RunID: runID, Identity: review.Identity, Login: review.Login, Verdict: review.Verdict, CommitSha: review.Commit,
		ReviewID: review.ReviewID, Url: review.URL, CreatedAt: formatTime(review.At),
	})
	if err != nil {
		return 0, errors.Join(fmt.Errorf("keep review of run %d on %s: %w", runID, review.Commit, err), tx.Rollback())
	}
	seq, err := addEntry(ctx, New(tx), runID, e)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("keep review of run %d on %s: add entry: %w", runID, review.Commit, err),
			tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("keep review of run %d on %s: commit: %w", runID, review.Commit, err)
	}
	return seq, nil
}

// DeleteRunReview forgets the review run runID stored on commit, if any.
func (s *Store) DeleteRunReview(ctx context.Context, runID int64, commit string) error {
	if err := New(s.writer).DeleteRunReview(ctx, DeleteRunReviewParams{RunID: runID, CommitSha: commit}); err != nil {
		return fmt.Errorf("delete review of run %d on %s: %w", runID, commit, err)
	}
	return nil
}

// RunReview returns the review run runID posted, or is posting, on commit, and false when it stored none there.
func (s *Store) RunReview(ctx context.Context, runID int64, commit string) (run.PostedReview, bool, error) {
	row, err := New(s.reader).RunReview(ctx, RunReviewParams{RunID: runID, CommitSha: commit})
	if errors.Is(err, sql.ErrNoRows) {
		return run.PostedReview{}, false, nil
	}
	if err != nil {
		return run.PostedReview{}, false, fmt.Errorf("read review of run %d on %s: %w", runID, commit, err)
	}
	at, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return run.PostedReview{}, false, fmt.Errorf("review of run %d on %s created_at %q: %w", runID, commit,
			row.CreatedAt, err)
	}
	return run.PostedReview{
		Identity: row.Identity, Login: row.Login, Verdict: row.Verdict, Commit: row.CommitSha, ReviewID: row.ReviewID,
		URL: row.Url, At: at,
	}, true, nil
}

// ReviewVerdicts returns, by identity, the latest approve or request_changes kept on the work item of run runID, on
// any commit and from any of its runs; comments and reviews still being posted are left out.
func (s *Store) ReviewVerdicts(ctx context.Context, runID int64) (map[string]string, error) {
	rows, err := New(s.reader).LatestReviewVerdicts(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read review verdicts of the work item of run %d: %w", runID, err)
	}
	verdicts := make(map[string]string, len(rows))
	for _, row := range rows {
		verdicts[row.Identity] = row.Verdict
	}
	return verdicts, nil
}
