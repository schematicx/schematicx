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

// ErrNoStep is returned when a run has no entry of the id asked for.
var ErrNoStep = errors.New("no such step")

// RunSteps is a page of a run's entries, newest first, with the run and how many entries it has at the same moment.
type RunSteps struct {
	Run   factory.Run
	Total int
	Steps []RunStep
}

// AgentRunSteps answers, of the latest run of agent agentNumber at station of the work item letter-number, the newest
// limit entries whose id is below before, or the newest of all when before is 0, read in one snapshot with the run. An
// unknown work item or agent answers ErrNotFound, and a before that is no entry of the run ErrNoStep.
func (s *Store) AgentRunSteps(ctx context.Context, letter string, number int, station string, agentNumber int,
	before int64, limit int,
) (RunSteps, error) {
	var page RunSteps
	err := s.readAgentRun(ctx, letter, number, station, agentNumber, func(q *Queries, r factory.Run) error {
		below := int64(math.MaxInt64)
		if before != 0 {
			if _, err := runStep(ctx, q, r.ID, before); err != nil {
				return err
			}
			below = before
		}
		total, err := q.CountRunEntries(ctx, r.ID)
		if err != nil {
			return err
		}
		rows, err := q.ListRunEntriesBefore(ctx, ListRunEntriesBeforeParams{
			RunID: r.ID, BeforeID: below, MaxEntries: int64(limit),
		})
		if err != nil {
			return err
		}
		page = RunSteps{Run: r, Total: int(total), Steps: make([]RunStep, 0, len(rows))}
		for _, row := range rows {
			e, err := toEntry(row)
			if err != nil {
				return err
			}
			page.Steps = append(page.Steps, RunStep{ID: row.ID, Entry: e})
		}
		return nil
	})
	if err != nil {
		return RunSteps{}, fmt.Errorf("steps of agent %s %d of %s: %w", station, agentNumber, factory.Ref(letter, number), err)
	}
	return page, nil
}

// AgentRunStep answers entry id of the latest run of agent agentNumber at station of the work item letter-number, read
// in one snapshot with the run. An unknown work item or agent answers ErrNotFound, and an id that is no entry of the
// run ErrNoStep.
func (s *Store) AgentRunStep(ctx context.Context, letter string, number int, station string, agentNumber int, id int64) (
	run factory.Run, step RunStep, err error,
) {
	err = s.readAgentRun(ctx, letter, number, station, agentNumber, func(q *Queries, r factory.Run) error {
		run = r
		step, err = runStep(ctx, q, r.ID, id)
		return err
	})
	if err != nil {
		return factory.Run{}, RunStep{}, fmt.Errorf("step %d of agent %s %d of %s: %w", id, station, agentNumber,
			factory.Ref(letter, number), err)
	}
	return run, step, nil
}

// readAgentRun calls read with an agent's latest run and the queries of the read transaction the run was read in.
func (s *Store) readAgentRun(ctx context.Context, letter string, number int, station string, agentNumber int,
	read func(q *Queries, r factory.Run) error,
) error {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	r, err := latestAgentRun(ctx, q, letter, number, station, agentNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return read(q, r)
}

func runStep(ctx context.Context, q *Queries, runID, id int64) (RunStep, error) {
	row, err := q.RunEntryByID(ctx, RunEntryByIDParams{RunID: runID, ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return RunStep{}, ErrNoStep
	}
	if err != nil {
		return RunStep{}, err
	}
	e, err := toEntry(row)
	if err != nil {
		return RunStep{}, err
	}
	return RunStep{ID: row.ID, Entry: e}, nil
}
