package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
)

// SaveCommentAttempt stores attempt as a comment run runID is about to post, or whose posting it lost the answer to,
// replacing what the run stored for the same text on the same PR.
func (s *Store) SaveCommentAttempt(ctx context.Context, runID int64, attempt factory.CommentAttempt) error {
	recorded := int64(0)
	if attempt.Recorded {
		recorded = 1
	}
	err := New(s.writer).SaveCommentAttempt(ctx, SaveCommentAttemptParams{
		RunID: runID, Pr: int64(attempt.PR), Text: attempt.Text, AfterID: attempt.AfterID, Recorded: recorded,
	})
	if err != nil {
		return fmt.Errorf("save comment attempt of run %d on PR #%d: %w", runID, attempt.PR, err)
	}
	return nil
}

// CommentAttempt returns the attempt run runID stored for text on PR pr, and false when it stored none.
func (s *Store) CommentAttempt(ctx context.Context, runID int64, pr int, text string) (factory.CommentAttempt, bool,
	error,
) {
	row, err := New(s.reader).CommentAttempt(ctx, CommentAttemptParams{RunID: runID, Pr: int64(pr), Text: text})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.CommentAttempt{}, false, nil
	}
	if err != nil {
		return factory.CommentAttempt{}, false, fmt.Errorf("read comment attempt of run %d on PR #%d: %w", runID, pr, err)
	}
	return factory.CommentAttempt{PR: pr, Text: text, AfterID: row.AfterID, Recorded: row.Recorded != 0}, true, nil
}

// DeleteCommentAttempt forgets the attempt run runID stored for text on PR pr, if any.
func (s *Store) DeleteCommentAttempt(ctx context.Context, runID int64, pr int, text string) error {
	err := New(s.writer).DeleteCommentAttempt(ctx, DeleteCommentAttemptParams{RunID: runID, Pr: int64(pr), Text: text})
	if err != nil {
		return fmt.Errorf("delete comment attempt of run %d on PR #%d: %w", runID, pr, err)
	}
	return nil
}

// SaveSubissueAttempt stores attempt as the id of the issue the work item of run runID is about to create for the task
// titled title, for which it holds none yet.
func (s *Store) SaveSubissueAttempt(ctx context.Context, runID int64, title, attempt string) error {
	err := New(s.writer).SaveSubissueAttempt(ctx, SaveSubissueAttemptParams{RunID: runID, Title: title, Attempt: attempt})
	if err != nil {
		return fmt.Errorf("save sub-issue attempt of run %d for %q: %w", runID, title, err)
	}
	return nil
}

// SubissueAttempt returns the attempt any run of run runID's work item stored for the task titled title, "" for none.
func (s *Store) SubissueAttempt(ctx context.Context, runID int64, title string) (string, error) {
	attempt, err := New(s.reader).SubissueAttempt(ctx, SubissueAttemptParams{RunID: runID, Title: title})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read sub-issue attempt of run %d for %q: %w", runID, title, err)
	}
	return attempt, nil
}

// DeleteSubissueAttempt forgets the attempt stored for the task titled title of run runID's work item, if any.
func (s *Store) DeleteSubissueAttempt(ctx context.Context, runID int64, title string) error {
	err := New(s.writer).DeleteSubissueAttempt(ctx, DeleteSubissueAttemptParams{RunID: runID, Title: title})
	if err != nil {
		return fmt.Errorf("delete sub-issue attempt of run %d for %q: %w", runID, title, err)
	}
	return nil
}
