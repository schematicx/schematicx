package worktree

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var errTestLimit = errors.New("the test's time limit passed")

// cloneWithCommit makes a git clone in a temporary folder holding one empty commit.
func cloneWithCommit(t *testing.T) string {
	t.Helper()
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "init"},
	} {
		if out, err := Git(t.Context(), clone, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return clone
}

// holdClone takes clone's lock as another run would and returns its release; the test's cleanup releases it too.
func holdClone(t *testing.T, clone string) func() {
	t.Helper()
	unlock, err := LockClone(t.Context(), clone)
	if err != nil {
		t.Fatalf("lock clone: %v", err)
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

func TestAdd_GivesUpAtItsTimeLimitWhileAnotherRunHoldsTheClone(t *testing.T) {
	t.Parallel()

	// Given a clone whose git calls another run holds, and a run whose time limit has passed
	clone := cloneWithCommit(t)
	holdClone(t, clone)
	ctx, cancel := context.WithTimeoutCause(t.Context(), 0, errTestLimit)
	defer cancel()
	worktreeDir := filepath.Join(t.TempDir(), "G-2")
	branch := "schematicx/G-2-another"

	// When the run adds its worktree
	_, err := Add(ctx, clone, branch, worktreeDir, false)

	// Then it gives up waiting, saying the clone was busy and the time limit passed, and adds no folder or branch
	if !errors.Is(err, ErrCloneBusy) || !errors.Is(err, errTestLimit) {
		t.Errorf("Add error = %v, want ErrCloneBusy and the time limit", err)
	}
	if _, err := os.Stat(worktreeDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree error = %v, want no folder", err)
	}
	if has, err := HasBranch(t.Context(), clone, branch); err != nil || has {
		t.Errorf("HasBranch = %v, %v, want no branch", has, err)
	}
}

func TestUnderCloneLock_RemovesTheWorktreeWhenAnotherRunHoldsTheCloneBeyondTheLimit(t *testing.T) {
	t.Parallel()

	// Given a run's worktree in a clone whose git calls another run holds past the removal's time limit
	ctx := t.Context()
	clone := cloneWithCommit(t)
	worktreeDir := filepath.Join(t.TempDir(), "G-3")
	if out, err := Git(ctx, clone, "worktree", "add", "--quiet", "-b", "schematicx/G-3-work", worktreeDir); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	holdClone(t, clone)
	limit := 2 * time.Second
	log := slog.New(slog.DiscardHandler)

	// When the run's worktree is removed under the clone's lock
	lockErr := UnderCloneLock(ctx, clone, limit, func() { _ = Remove(ctx, clone, worktreeDir, limit, log) })

	// Then the worktree is gone, removed without the lock
	if _, err := os.Stat(worktreeDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree error = %v, want it gone", err)
	}
	if !errors.Is(lockErr, ErrCloneBusy) {
		t.Errorf("UnderCloneLock error = %v, want ErrCloneBusy", lockErr)
	}
}
