package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
)

// SpawnRun stores a queued run at station spawned by the run parentRunID on its work item, numbered one above the
// highest number of the work item's runs at that station, with title and message, one level deeper than its spawner
// and without a session, and bumps the work item's seq, in one transaction. It returns the run's id and number. An
// unknown spawner answers ErrNotFound.
func (s *Store) SpawnRun(ctx context.Context, parentRunID int64, station, title, message string, at time.Time) (
	runID int64, number int, err error,
) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		runID, number, err = spawnRun(ctx, New(tx), parentRunID, station, title, message, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return runID, number, nil
		}
	}
	return 0, 0, fmt.Errorf("spawn a run at %s from run %d: %w", station, parentRunID, err)
}

func spawnRun(ctx context.Context, q *Queries, parentRunID int64, station, title, message string, at time.Time) (
	int64, int, error,
) {
	workItemID, err := q.WorkItemIDOfRun(ctx, parentRunID)
	if err != nil {
		return 0, 0, notFound(err)
	}
	number, err := q.NextAgentNumber(ctx, NextAgentNumberParams{WorkItemID: workItemID, Station: station})
	if err != nil {
		return 0, 0, fmt.Errorf("agent number: %w", err)
	}
	runID, err := q.InsertSpawnedRun(ctx, InsertSpawnedRunParams{
		StartedAt: formatTime(at), Station: station, AgentNumber: number, SpawnTitle: title, SpawnMessage: message,
		ParentRunID: parentRunID,
	})
	if err != nil {
		return 0, 0, notFound(err)
	}
	if _, err := q.BumpWorkItemSeqForRun(ctx, runID); err != nil {
		return 0, 0, fmt.Errorf("bump seq: %w", err)
	}
	return runID, int(number), nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ListQueuedSpawns returns the queued spawned runs with their work items, oldest first.
func (s *Store) ListQueuedSpawns(ctx context.Context) ([]run.QueuedSpawn, error) {
	rows, err := New(s.reader).ListQueuedSpawns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list queued spawns: %w", err)
	}
	spawns := make([]run.QueuedSpawn, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem)
		if err != nil {
			return nil, fmt.Errorf("list queued spawns: %w", err)
		}
		spawns = append(spawns, run.QueuedSpawn{
			ID: row.RunID, Item: w, Station: row.RunStation, Number: int(row.AgentNumber),
			SpawnedBy: run.SpawnedBy{
				RunID: row.ParentRunID, Station: row.ParentStation, Number: int(row.ParentNumber),
			},
			Title: row.SpawnTitle, Message: row.SpawnMessage, Depth: int(row.Depth),
		})
	}
	return spawns, nil
}

// StartQueuedSpawn moves the queued spawned run runID to running, started at at. A run that is not a queued spawn
// answers ErrNotFound and nothing changes.
func (s *Store) StartQueuedSpawn(ctx context.Context, runID int64, at time.Time) error {
	n, err := New(s.writer).StartQueuedSpawn(ctx, StartQueuedSpawnParams{StartedAt: formatTime(at), ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("start spawned run %d: %w", runID, err)
	}
	return nil
}
