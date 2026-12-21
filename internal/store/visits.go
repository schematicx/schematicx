package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// CountedVisits is the number of done runs at station on run runID's work item that count toward the station's limit,
// and the visits granted past that limit: those after the latest run that failed with limitReason and was retried
// without a grant.
func (s *Store) CountedVisits(ctx context.Context, runID int64, station, limitReason string) (visits, granted int,
	err error,
) {
	row, err := New(s.reader).CountedVisits(ctx, CountedVisitsParams{
		RunID: runID, Station: station, LimitReason: limitReason,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("count visits to %s for run %d: %w", station, runID, err)
	}
	return int(row.Visits), int(row.Granted), nil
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
