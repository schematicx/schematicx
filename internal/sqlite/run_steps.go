package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/schematicx/schematicx/internal/factory"
)

// RunStep is one entry of a run with its row id; ids only grow as entries are added, so they page without gaps.
type RunStep struct {
	ID    int64
	Entry factory.Entry
}

// RunSteps answers the newest limit entries of run runID whose id is below before, or the newest of all when before
// is 0, newest first, and how many entries the run has, read in one snapshot.
func (s *Store) RunSteps(ctx context.Context, runID, before int64, limit int) ([]RunStep, int, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, fmt.Errorf("steps of run %d: %w", runID, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	total, err := q.CountRunEntries(ctx, runID)
	if err != nil {
		return nil, 0, fmt.Errorf("steps of run %d: %w", runID, err)
	}
	rows, err := q.ListRunEntriesBefore(ctx, ListRunEntriesBeforeParams{
		RunID: runID, BeforeID: before, MaxEntries: int64(limit),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("steps of run %d: %w", runID, err)
	}
	steps := make([]RunStep, 0, len(rows))
	for _, row := range rows {
		e, err := toEntry(row)
		if err != nil {
			return nil, 0, fmt.Errorf("steps of run %d: %w", runID, err)
		}
		steps = append(steps, RunStep{ID: row.ID, Entry: e})
	}
	return steps, int(total), nil
}

// RunStep answers entry id of run runID; an entry of another run, or none, answers ErrNotFound.
func (s *Store) RunStep(ctx context.Context, runID, id int64) (RunStep, error) {
	row, err := New(s.reader).RunEntryByID(ctx, RunEntryByIDParams{RunID: runID, ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return RunStep{}, fmt.Errorf("step %d of run %d: %w", id, runID, err)
	}
	e, err := toEntry(row)
	if err != nil {
		return RunStep{}, fmt.Errorf("step %d of run %d: %w", id, runID, err)
	}
	return RunStep{ID: row.ID, Entry: e}, nil
}
