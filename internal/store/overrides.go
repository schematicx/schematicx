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

// EndWorkItem ends the work item letter-number without an agent, as a run done toward factory.End does, in one change: a
// new main-line run at the work item's station, numbered next there, ends done with finish and last as its done entry,
// the work item is marked ended and its wait cleared. It returns the run's id, the entry's seq and the seq after the
// whole change. A work item with a queued, running or waiting run answers factory.ErrStatusDiffers and nothing changes; an
// unknown one answers ErrNotFound. history, when not nil, is added to the work item's history in the same change.
func (s *Store) EndWorkItem(ctx context.Context, letter string, number int, last factory.Entry, finish factory.Finish,
	at time.Time, history *factory.HistoryEntry,
) (runID, entrySeq, endSeq int64, err error) {
	ref := factory.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("end %s: %w", ref, err)
	}
	fail := func(what string, err error) (int64, int64, int64, error) {
		return 0, 0, 0, errors.Join(fmt.Errorf("end %s: %s: %w", ref, what, err), tx.Rollback())
	}
	q := New(tx)
	row, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{Letter: factory.NormalLetter(letter), Number: int64(number)})
	w := row.WorkItem
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return fail("read work item", err)
	}
	unended, err := q.CountUnendedRunsOfWorkItem(ctx, w.ID)
	if err != nil {
		return fail("count unended runs", err)
	}
	if unended > 0 {
		return fail("check runs", factory.ErrStatusDiffers)
	}
	agentNumber, err := q.NextAgentNumber(ctx, NextAgentNumberParams{WorkItemID: w.ID, Station: w.Station})
	if err != nil {
		return fail("agent number", err)
	}
	if runID, _, err = queueAgent(ctx, q, w.ID, w.Station, agentNumber, at); err != nil {
		return fail("store run", err)
	}
	if _, err := q.StartQueuedRun(ctx, StartQueuedRunParams{StartedAt: formatTime(at), WorkItemID: w.ID}); err != nil {
		return fail("start run", err)
	}
	if entrySeq, err = addEntry(ctx, q, runID, last); err != nil {
		return fail("add "+last.Kind+" entry", err)
	}
	if endSeq, err = finishRun(ctx, q, runID, factory.RunDone, "", finish, at); err != nil {
		return fail("finish run", err)
	}
	if err := endWorkItem(ctx, q, runID); err != nil {
		return fail("mark ended", err)
	}
	if err := q.ClearWaitOfWorkItem(ctx, w.ID); err != nil {
		return fail("clear wait", err)
	}
	if err := addHistory(ctx, q, letter, number, history); err != nil {
		return fail("history", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("end %s: commit: %w", ref, err)
	}
	return runID, entrySeq, endSeq, nil
}

// MoveReviewedHead replaces run runID's reviewed head oldHead with newHead and adds history, when not nil, to its work
// item's history, in one transaction. A run whose reviewed head is not oldHead, or no such run, answers
// factory.ErrStatusDiffers; one that is not run.LatestReview of its work item's runs by isReview answers a
// *run.NewerReviewError; and nothing changes.
func (s *Store) MoveReviewedHead(ctx context.Context, runID int64, oldHead, newHead string,
	isReview func(r factory.Run) bool, history *factory.HistoryEntry,
) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("move reviewed head of run %d to %s: %w", runID, newHead, err)
	}
	q := New(tx)
	err = latestReviewIs(ctx, q, runID, isReview)
	var n int64
	if err == nil {
		n, err = q.MoveRunReviewedHead(ctx, MoveRunReviewedHeadParams{NewHead: newHead, ID: runID, OldHead: oldHead})
	}
	if err == nil && n == 0 {
		err = factory.ErrStatusDiffers
	}
	if err == nil {
		err = addRunHistory(ctx, q, runID, history)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("move reviewed head of run %d to %s: %w", runID, newHead, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("move reviewed head of run %d to %s: commit: %w", runID, newHead, err)
	}
	return nil
}

// latestReviewIs checks, inside the write, that run runID is still its work item's latest finished review: a review
// that ends goes through the same writer, so none can finish between this check and the move.
func latestReviewIs(ctx context.Context, q *Queries, runID int64, isReview func(r factory.Run) bool) error {
	workItemID, err := q.WorkItemIDOfRun(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return factory.ErrStatusDiffers
	}
	if err != nil {
		return err
	}
	rows, err := q.ListRunsOfWorkItem(ctx, workItemID)
	if err != nil {
		return err
	}
	runs := make([]factory.Run, 0, len(rows))
	for _, row := range rows {
		r, err := toRun(row)
		if err != nil {
			return err
		}
		runs = append(runs, r)
	}
	if latest, ok := run.LatestReview(runs, isReview); ok && latest.ID != runID {
		return &run.NewerReviewError{Latest: latest}
	}
	return nil
}
