package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// QueueRetry adds a queued run, at at, to the work item letter-number when its latest main-line run is still the
// failed run failedRunID, else answers run.ErrStatusDiffers. The queued run keeps note, the person's note on the
// retry. When text is not nil it also stores text as the work item's issue title and body and marks the queued run as
// starting from updated issue text, in one transaction, which also adds history, when not nil, to the work item's
// history. The branch keeps its name.
func (s *Store) QueueRetry(ctx context.Context, letter string, number int, failedRunID int64, at time.Time,
	text *run.IssueText, note string, history *workitem.HistoryEntry,
) (int64, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue retry of %s: %w", ref, err)
	}
	q := New(tx)
	seq, err := queueRetry(ctx, q, letter, number, failedRunID, at, text, note)
	if err == nil {
		err = addHistory(ctx, q, letter, number, history)
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue retry of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue retry of %s: commit: %w", ref, err)
	}
	return seq, nil
}

func queueRetry(ctx context.Context, q *Queries, letter string, number int, failedRunID int64, at time.Time,
	text *run.IssueText, note string,
) (int64, error) {
	seq, err := queueRun(ctx, q, letter, number, run.Failed, failedRunID, at)
	if err != nil {
		return seq, err
	}
	if note != "" {
		if _, err := q.SetQueuedRunRetryNote(ctx, SetQueuedRunRetryNoteParams{
			RetryNote: note, Letter: workitem.NormalLetter(letter), Number: int64(number),
		}); err != nil {
			return 0, fmt.Errorf("set retry note: %w", err)
		}
	}
	if text == nil {
		return seq, nil
	}
	return seq, updateIssueText(ctx, q, workitem.NormalLetter(letter), number, text.Title, text.Body)
}

// QueueGrantedRetry grants one more visit to station past its limit for the failed run failedRunID and queues a
// retry of it as QueueRetry does, in one transaction; a work item whose latest main-line run is no longer that run
// answers run.ErrStatusDiffers and gets no grant. history, when not nil, is added to the work item's history in the
// same transaction.
func (s *Store) QueueGrantedRetry(ctx context.Context, letter string, number int, failedRunID int64, station string,
	at time.Time, text *run.IssueText, history *workitem.HistoryEntry,
) (int64, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("queue granted retry of %s: %w", ref, err)
	}
	q := New(tx)
	seq, err := queueRetry(ctx, q, letter, number, failedRunID, at, text, "")
	if err == nil {
		err = q.InsertVisitGrant(ctx, InsertVisitGrantParams{RunID: failedRunID, Station: station})
	}
	if err == nil {
		err = addHistory(ctx, q, letter, number, history)
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("queue granted retry of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("queue granted retry of %s: commit: %w", ref, err)
	}
	return seq, nil
}
