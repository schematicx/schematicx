package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// SpawnRun stores a queued run at station spawned by the run parentRunID on its work item, numbered one above the
// highest number of the work item's runs at that station, with title and message and the number of the sub-issue it
// builds, 0 for none, one level deeper than its spawner and without a session, and bumps the work item's seq, in one
// transaction. It returns the run's id and number. An unknown spawner answers ErrNotFound.
func (s *Store) SpawnRun(ctx context.Context, parentRunID int64, station, title, message string, subissue int,
	at time.Time,
) (runID int64, number int, err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		runID, number, err = spawnRun(ctx, New(tx), parentRunID, station, title, message, subissue, at)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return runID, number, nil
		}
	}
	return 0, 0, fmt.Errorf("spawn a run at %s from run %d: %w", station, parentRunID, err)
}

func spawnRun(ctx context.Context, q *Queries, parentRunID int64, station, title, message string, subissue int,
	at time.Time,
) (int64, int, error) {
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
		SpawnSubissue: int64(subissue), ParentRunID: parentRunID,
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

// ListQueuedSpawns returns the queued spawned runs with their work items and, for one queued again to resume its
// session, that resume, oldest first.
func (s *Store) ListQueuedSpawns(ctx context.Context) ([]factory.QueuedSpawn, error) {
	rows, err := New(s.reader).ListQueuedSpawns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list queued spawns: %w", err)
	}
	spawns := make([]factory.QueuedSpawn, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem, row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list queued spawns: %w", err)
		}
		spawns = append(spawns, factory.QueuedSpawn{
			ID: row.RunID, Item: w, Station: row.RunStation, Number: int(row.AgentNumber),
			SpawnedBy: factory.SpawnedBy{
				RunID: row.ParentRunID, Station: row.ParentStation, Number: int(row.ParentNumber),
			},
			Title: row.SpawnTitle, Message: row.SpawnMessage, Depth: int(row.Depth),
			Resume: factory.QueuedResume{
				Session: row.SessionID, Prompt: row.ResumePrompt,
				Usage: factory.Usage{
					InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CacheReadTokens: row.CacheReadTokens,
					CacheCreationTokens: row.CacheCreationTokens,
				},
			},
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

// SetSpawnBranch stores branch as the branch the spawned run runID works on. A run that is not spawned answers
// ErrNotFound and nothing changes.
func (s *Store) SetSpawnBranch(ctx context.Context, runID int64, branch string) error {
	n, err := New(s.writer).SetRunSpawnBranch(ctx, SetRunSpawnBranchParams{SpawnBranch: branch, ID: runID})
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set branch of spawned run %d: %w", runID, err)
	}
	return nil
}

// ListSpawns returns the spawns of the agent of run runID, made in any of its runs, with their branches, the sub-issues
// they build and whether each has ended, oldest first.
func (s *Store) ListSpawns(ctx context.Context, runID int64) ([]factory.Spawn, error) {
	rows, err := New(s.reader).ListSpawns(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list spawns of run %d's agent: %w", runID, err)
	}
	spawns := make([]factory.Spawn, 0, len(rows))
	for _, row := range rows {
		spawns = append(spawns, factory.Spawn{
			RunID: row.ID, Station: row.Station, Number: int(row.AgentNumber), Branch: row.SpawnBranch,
			Ended: row.Ended == 1, Subissue: int(row.SpawnSubissue),
		})
	}
	return spawns, nil
}

// SpawnTally counts the spawns of every run of the agent of run runID (its work item, station and agent number): those
// not collected yet, and those at each station. Recreates RunQueries.spawnTally of the old engine at 723c29a5.
func (s *Store) SpawnTally(ctx context.Context, runID int64) (factory.SpawnTally, error) {
	rows, err := New(s.reader).SpawnTally(ctx, runID)
	if err != nil {
		return factory.SpawnTally{}, fmt.Errorf("tally spawns of run %d's agent: %w", runID, err)
	}
	tally := factory.SpawnTally{ByStation: map[string]int{}}
	for _, row := range rows {
		tally.Uncollected += int(row.Uncollected)
		tally.ByStation[row.Station] = int(row.Spawned)
	}
	return tally, nil
}

// CountUncollectedSpawns returns how many spawns of the agent of run runID, made in any of its runs, are not collected.
func (s *Store) CountUncollectedSpawns(ctx context.Context, runID int64) (int, error) {
	n, err := New(s.reader).CountUncollectedSpawns(ctx, runID)
	if err != nil {
		return 0, fmt.Errorf("count uncollected spawns of run %d: %w", runID, err)
	}
	return int(n), nil
}

// ParkRunOnSpawns moves the running run runID to waiting on its spawns and bumps its work item's seq, in one
// transaction, returning the seq. A run that is not running answers ErrNotFound and nothing changes.
func (s *Store) ParkRunOnSpawns(ctx context.Context, runID int64) (int64, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		q := New(tx)
		var n, seq int64
		n, err = q.ParkRunOnSpawns(ctx, runID)
		if err == nil && n == 0 {
			err = ErrNotFound
		}
		if err == nil {
			seq, err = q.BumpWorkItemSeqForRun(ctx, runID)
		}
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return seq, nil
		}
	}
	return 0, fmt.Errorf("park run %d on its spawns: %w", runID, err)
}

// ListCollectableSpawners returns the runs waiting on their spawns that have at least one uncollected spawn and whose
// uncollected spawns have all ended, done or failed, with their work items, oldest run first.
func (s *Store) ListCollectableSpawners(ctx context.Context) ([]factory.WaitingSpawner, error) {
	rows, err := New(s.reader).ListCollectableSpawners(ctx)
	if err != nil {
		return nil, fmt.Errorf("list collectable spawners: %w", err)
	}
	spawners := make([]factory.WaitingSpawner, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem, row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list collectable spawners: %w", err)
		}
		spawners = append(spawners, factory.WaitingSpawner{ID: row.RunID, Item: w, Spawn: spawnColumns{
			runID: row.RunID, station: row.RunStation, number: row.AgentNumber, parentRunID: row.ParentRunID,
			parentStation: row.ParentStation, parentNumber: row.ParentNumber, title: row.SpawnTitle,
			message: row.SpawnMessage, depth: row.Depth,
		}.spawn(w)})
	}
	return spawners, nil
}

// spawnColumns are a run's columns that describe it as a spawn.
type spawnColumns struct {
	runID, number, parentRunID, parentNumber, depth int64
	station, parentStation, title, message          string
}

// spawn is the run of w these columns describe as its spawn, nil when it is on w's main line.
func (c spawnColumns) spawn(w factory.WorkItem) *factory.QueuedSpawn {
	if c.parentRunID == 0 {
		return nil
	}
	return &factory.QueuedSpawn{
		ID: c.runID, Item: w, Station: c.station, Number: int(c.number),
		SpawnedBy: factory.SpawnedBy{RunID: c.parentRunID, Station: c.parentStation, Number: int(c.parentNumber)},
		Title:     c.title, Message: c.message, Depth: int(c.depth),
	}
}

// CollectSpawns marks the ended uncollected spawns of the agent of run runID, made in any of its runs, as collected,
// moves the run, which waits on them,
// back to running, clearing its MCP token so the token of its earlier turn is refused, and bumps its work item's seq,
// in one transaction. It returns the collected spawns' results, oldest first, with the run's session and tokens and
// the seq. A run that is not waiting on its spawns, has none uncollected, or has one that has not ended answers
// ErrNotFound and nothing changes.
func (s *Store) CollectSpawns(ctx context.Context, runID int64) (factory.Collected, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err == nil {
		var c factory.Collected
		c, err = collectSpawns(ctx, New(tx), runID)
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		} else if err = tx.Commit(); err == nil {
			return c, nil
		}
	}
	return factory.Collected{}, fmt.Errorf("collect spawns of run %d: %w", runID, err)
}

func collectSpawns(ctx context.Context, q *Queries, runID int64) (factory.Collected, error) {
	unended, err := q.CountUnendedSpawns(ctx, runID)
	if err != nil {
		return factory.Collected{}, err
	}
	if unended > 0 {
		return factory.Collected{}, ErrNotFound
	}
	rows, err := q.ListEndedUncollectedSpawns(ctx, runID)
	if err != nil {
		return factory.Collected{}, err
	}
	if len(rows) == 0 {
		return factory.Collected{}, ErrNotFound
	}
	c := factory.Collected{Results: make([]factory.SpawnResult, 0, len(rows))}
	for _, row := range rows {
		if _, err := q.MarkSpawnCollected(ctx, row.ID); err != nil {
			return factory.Collected{}, fmt.Errorf("mark run %d collected: %w", row.ID, err)
		}
		c.Results = append(c.Results, factory.SpawnResult{
			Station: row.Station, Number: int(row.AgentNumber), Title: row.SpawnTitle, Status: factory.Status(row.Status),
			Outcome: row.FinishOutcome, Summary: row.FinishSummary, Reason: row.FailureReason, Branch: row.SpawnBranch,
			Subissue: int(row.SpawnSubissue),
		})
	}
	n, err := q.ResumeSpawner(ctx, runID)
	if err == nil && n == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return factory.Collected{}, err
	}
	spawner, err := q.SessionAndTokensOfRun(ctx, runID)
	if err != nil {
		return factory.Collected{}, fmt.Errorf("session: %w", err)
	}
	c.Session = spawner.SessionID
	c.Usage = factory.Usage{
		InputTokens: spawner.InputTokens, OutputTokens: spawner.OutputTokens, CacheReadTokens: spawner.CacheReadTokens,
		CacheCreationTokens: spawner.CacheCreationTokens,
	}
	if c.Seq, err = q.BumpWorkItemSeqForRun(ctx, runID); err != nil {
		return factory.Collected{}, fmt.Errorf("bump seq: %w", err)
	}
	return c, nil
}

// CountLiveSpawns counts, by station, the running and queued spawns of the work items of letter that are not done.
// A station without one is left out.
func (s *Store) CountLiveSpawns(ctx context.Context, letter string) (map[string]int, error) {
	rows, err := New(s.reader).CountLiveSpawnsByStation(ctx, letter)
	if err != nil {
		return nil, fmt.Errorf("count live spawns of letter %s: %w", letter, err)
	}
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[row.Station] = int(row.Spawned)
	}
	return counts, nil
}
