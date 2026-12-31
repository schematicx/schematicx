package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
)

// SaveCommentAttempt stores attempt as a comment run runID is about to post; it holds none for the text on the PR yet.
func (s *Store) SaveCommentAttempt(ctx context.Context, runID int64, attempt factory.CommentAttempt) error {
	err := New(s.writer).SaveCommentAttempt(ctx, SaveCommentAttemptParams{
		RunID: runID, Pr: int64(attempt.PR), Text: attempt.Text, AfterID: attempt.AfterID,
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
	afterID, err := New(s.reader).CommentAttempt(ctx, CommentAttemptParams{RunID: runID, Pr: int64(pr), Text: text})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.CommentAttempt{}, false, nil
	}
	if err != nil {
		return factory.CommentAttempt{}, false, fmt.Errorf("read comment attempt of run %d on PR #%d: %w", runID, pr, err)
	}
	return factory.CommentAttempt{PR: pr, Text: text, AfterID: afterID}, true, nil
}

// RecordComment appends e, the entry of attempt's comment, to run runID, bumps its work item's seq and forgets the
// attempt, in one transaction, and returns the new seq.
func (s *Store) RecordComment(ctx context.Context, runID int64, attempt factory.CommentAttempt, e factory.Entry,
) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("record comment of run %d on PR #%d: %w", runID, attempt.PR, err)
	}
	q := New(tx)
	seq, err := addEntry(ctx, q, runID, e)
	if err == nil {
		err = q.DeleteCommentAttempt(ctx,
			DeleteCommentAttemptParams{RunID: runID, Pr: int64(attempt.PR), Text: attempt.Text})
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("record comment of run %d on PR #%d: %w", runID, attempt.PR, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("record comment of run %d on PR #%d: commit: %w", runID, attempt.PR, err)
	}
	return seq, nil
}

// DeleteCommentAttempt forgets the attempt run runID stored for text on PR pr, if any.
func (s *Store) DeleteCommentAttempt(ctx context.Context, runID int64, pr int, text string) error {
	err := New(s.writer).DeleteCommentAttempt(ctx, DeleteCommentAttemptParams{RunID: runID, Pr: int64(pr), Text: text})
	if err != nil {
		return fmt.Errorf("delete comment attempt of run %d on PR #%d: %w", runID, pr, err)
	}
	return nil
}

// SaveSubissueAttempt stores attempt as an issue the work item of run runID is about to create; it holds none for the
// title yet.
func (s *Store) SaveSubissueAttempt(ctx context.Context, runID int64, attempt factory.SubissueAttempt) error {
	err := New(s.writer).SaveSubissueAttempt(ctx, SaveSubissueAttemptParams{
		RunID: runID, Title: attempt.Title, Attempt: attempt.ID, AfterKey: attempt.After,
	})
	if err != nil {
		return fmt.Errorf("save sub-issue attempt of run %d for %q: %w", runID, attempt.Title, err)
	}
	return nil
}

// SubissueAttempt returns the attempt any run of run runID's work item stored for the task titled title, and false when
// none did.
func (s *Store) SubissueAttempt(ctx context.Context, runID int64, title string) (factory.SubissueAttempt, bool, error) {
	row, err := New(s.reader).SubissueAttempt(ctx, SubissueAttemptParams{RunID: runID, Title: title})
	if errors.Is(err, sql.ErrNoRows) {
		return factory.SubissueAttempt{}, false, nil
	}
	if err != nil {
		return factory.SubissueAttempt{}, false, fmt.Errorf("read sub-issue attempt of run %d for %q: %w", runID, title, err)
	}
	return factory.SubissueAttempt{Title: title, ID: row.Attempt, After: row.AfterKey}, true, nil
}

// DeleteSubissueAttempt forgets the attempt stored for the task titled title of run runID's work item, if any.
func (s *Store) DeleteSubissueAttempt(ctx context.Context, runID int64, title string) error {
	err := New(s.writer).DeleteSubissueAttempt(ctx, DeleteSubissueAttemptParams{RunID: runID, Title: title})
	if err != nil {
		return fmt.Errorf("delete sub-issue attempt of run %d for %q: %w", runID, title, err)
	}
	return nil
}
