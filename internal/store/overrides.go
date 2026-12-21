package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// EndWorkItem ends the work item letter-number without an agent, as a run done toward run.End does, in one change: a
// new main-line run at the work item's station, numbered next there, ends done with finish and last as its done entry,
// the work item is marked ended and its wait cleared. It returns the run's id, the entry's seq and the seq after the
// whole change. A work item with a queued, running or waiting run answers run.ErrStatusDiffers and nothing changes; an
// unknown one answers ErrNotFound. history, when not nil, is added to the work item's history in the same change.
func (s *Store) EndWorkItem(ctx context.Context, letter string, number int, last run.Entry, finish run.Finish,
	at time.Time, history *workitem.HistoryEntry,
) (runID, entrySeq, endSeq int64, err error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("end %s: %w", ref, err)
	}
	fail := func(what string, err error) (int64, int64, int64, error) {
		return 0, 0, 0, errors.Join(fmt.Errorf("end %s: %s: %w", ref, what, err), tx.Rollback())
	}
	q := New(tx)
	w, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{Letter: workitem.NormalLetter(letter), Number: int64(number)})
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
		return fail("check runs", run.ErrStatusDiffers)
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
	if endSeq, err = finishRun(ctx, q, runID, run.Done, "", finish, at); err != nil {
		return fail("finish run", err)
	}
	if err := q.EndWorkItemForRun(ctx, runID); err != nil {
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
// run.ErrStatusDiffers and nothing changes.
func (s *Store) MoveReviewedHead(ctx context.Context, runID int64, oldHead, newHead string,
	history *workitem.HistoryEntry,
) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("move reviewed head of run %d to %s: %w", runID, newHead, err)
	}
	q := New(tx)
	n, err := q.MoveRunReviewedHead(ctx, MoveRunReviewedHeadParams{NewHead: newHead, ID: runID, OldHead: oldHead})
	if err == nil && n == 0 {
		err = run.ErrStatusDiffers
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
