package engine_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// holdClone holds f's clone's lock, as another work item's clean-up does, until the returned release.
func holdClone(t *testing.T, f fixture) func() {
	t.Helper()
	unlock, err := worktree.LockClone(t.Context(), f.clone)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	t.Cleanup(release)
	return release
}

// waitForActiveRun waits until f's engine has a run going and answers its ID.
func waitForActiveRun(t *testing.T, f fixture) int64 {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if ids := f.engine.ActiveRuns(); len(ids) == 1 {
			return ids[0]
		}
		if time.Now().After(deadline) {
			t.Fatal("no run started within 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunOnce_StartsTheAgentWhenTheClonesLockIsHeldPastTheRunsTimeLimit(t *testing.T) {
	// Given a station with a time limit of 1s, a claude that records its call, and the clone's lock held by another
	// work item's clean-up
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	release := holdClone(t, f)

	// When the engine runs once and the lock is released 2s after the run started
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	waitForActiveRun(t, f)
	time.Sleep(2 * time.Second)
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s after the lock was released")
	}

	// Then the agent ran and the run is done
	if _, err := os.Stat(calls); err != nil {
		t.Errorf("claude calls file: %v, want claude run", err)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestStopRun_EndsARunWaitingForTheClonesLockBeforeItsAgentStarts(t *testing.T) {
	t.Parallel()

	// Given a run waiting for the clone's lock, held by another work item's clean-up, and a claude that records its call
	f := newFixture(t, "")
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	release := holdClone(t, f)
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	runID := waitForActiveRun(t, f)

	// When the run is stopped while the lock is still held
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := f.engine.StopRun(stopCtx, runID, "It looks stuck", nil)
	release()
	if runErr := <-done; runErr != nil {
		t.Fatalf("RunOnce: %v", runErr)
	}

	// Then the stop is accepted, the run failed with its reason and the agent never ran
	if err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed ||
		d.Run.FailureReason != "It looks stuck" {
		t.Errorf("run = %+v, want failed with %q", d.Run, "It looks stuck")
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}
