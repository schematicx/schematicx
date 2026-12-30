package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// AddCleanup stores c, due at once, and returns its id; c's ID, Attempts, NextTry and LastError are ignored.
func (s *Store) AddCleanup(ctx context.Context, c factory.Cleanup, at time.Time) (int64, error) {
	id, err := New(s.writer).AddCleanup(ctx, AddCleanupParams{
		WorkItem: c.WorkItem, Repo: c.Repo, RunID: c.RunID, SpawnRunID: c.SpawnRunID, Kind: string(c.Kind),
		KeepWork: boolInt(c.KeepWork), ClaimBranch: boolInt(c.ClaimBranch), NextTry: formatLease(at),
		CreatedAt: formatTime(at),
	})
	if err != nil {
		return 0, fmt.Errorf("add %s clean-up of %s: %w", c.Kind, c.WorkItem, err)
	}
	return id, nil
}

// DueCleanups returns the clean-ups whose next try is at or before now, oldest first.
func (s *Store) DueCleanups(ctx context.Context, now time.Time) ([]factory.Cleanup, error) {
	rows, err := New(s.reader).ListDueCleanups(ctx, formatLease(now))
	if err != nil {
		return nil, fmt.Errorf("list due clean-ups: %w", err)
	}
	return cleanupsOf(rows)
}

// Cleanups returns every clean-up, oldest first.
func (s *Store) Cleanups(ctx context.Context) ([]factory.Cleanup, error) {
	rows, err := New(s.reader).ListCleanups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list clean-ups: %w", err)
	}
	return cleanupsOf(rows)
}

// DeleteCleanup removes the clean-up id, once carried out or no longer owed.
func (s *Store) DeleteCleanup(ctx context.Context, id int64) error {
	if err := New(s.writer).DeleteCleanup(ctx, id); err != nil {
		return fmt.Errorf("delete clean-up %d: %w", id, err)
	}
	return nil
}

// FailCleanup records a try of the clean-up id that failed with failure, and makes it due again at nextTry.
func (s *Store) FailCleanup(ctx context.Context, id int64, failure string, nextTry time.Time) error {
	err := New(s.writer).FailCleanup(ctx, FailCleanupParams{LastError: failure, NextTry: formatLease(nextTry), ID: id})
	if err != nil {
		return fmt.Errorf("record the failed clean-up %d: %w", id, err)
	}
	return nil
}

// CleanupSuperseded reports whether the folder the clean-up id would remove is in use again, so carrying it out would
// remove or stop another turn's work: its run is running again, a later run of the main line has started in the
// main line's worktree, or, for removing every temporary folder, any run is running. A clean-up no longer stored is
// answered factory.ErrCleanupGone.
func (s *Store) CleanupSuperseded(ctx context.Context, id int64) (bool, error) {
	superseded, err := New(s.reader).CleanupSuperseded(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = factory.ErrCleanupGone
	}
	if err != nil {
		return false, fmt.Errorf("read whether clean-up %d is superseded: %w", id, err)
	}
	return superseded != 0, nil
}

func cleanupsOf(rows []Cleanup) ([]factory.Cleanup, error) {
	cleanups := make([]factory.Cleanup, 0, len(rows))
	for _, row := range rows {
		times, err := parseTimes(row.NextTry, row.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("read clean-up %d: %w", row.ID, err)
		}
		cleanups = append(cleanups, factory.Cleanup{
			ID: row.ID, Kind: factory.CleanupKind(row.Kind), WorkItem: row.WorkItem, Repo: row.Repo, RunID: row.RunID,
			SpawnRunID: row.SpawnRunID, KeepWork: row.KeepWork != 0, ClaimBranch: row.ClaimBranch != 0, Attempts: int(row.Attempts), NextTry: times[0],
			LastError: row.LastError, CreatedAt: times[1],
		})
	}
	return cleanups, nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
