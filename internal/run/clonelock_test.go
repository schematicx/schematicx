package run

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestAddWorktree_GivesUpAtItsTimeLimitWhileAnotherRunHoldsTheClone(t *testing.T) {
	t.Parallel()

	// Given a clone whose git calls another run holds, and a run whose time limit has passed
	clone := t.TempDir()
	held, _ := cloneLocks.LoadOrStore(clone, make(chan struct{}, 1))
	lock, ok := held.(chan struct{})
	if !ok {
		t.Fatalf("cloneLocks holds %T, want chan struct{}", held)
	}
	lock <- struct{}{}
	t.Cleanup(func() { <-lock })
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errTimeLimit)

	// When the run adds its worktree
	_, err := addWorktree(ctx, clone, "schematicx/G-2-another", filepath.Join(t.TempDir(), "G-2"), false)

	// Then it gives up waiting, saying the clone was busy and the time limit passed
	if !errors.Is(err, errCloneBusy) || !errors.Is(err, errTimeLimit) {
		t.Errorf("addWorktree error = %v, want errCloneBusy and errTimeLimit", err)
	}
}
