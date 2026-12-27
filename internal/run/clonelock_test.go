package run

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/worktree"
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

func TestRemoveRunWorktree_RemovesTheWorktreeWhenAnotherRunHoldsTheCloneBeyondTheLimit(t *testing.T) {
	t.Parallel()

	// Given a run's worktree in a clone whose git calls another run holds past the removal's time limit
	ctx := t.Context()
	clone := t.TempDir()
	worktreeDir := filepath.Join(t.TempDir(), "G-3")
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"worktree", "add", "--quiet", "-b", "schematicx/G-3-work", worktreeDir},
	} {
		if out, err := worktree.Git(ctx, clone, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	held, _ := cloneLocks.LoadOrStore(clone, make(chan struct{}, 1))
	lock, ok := held.(chan struct{})
	if !ok {
		t.Fatalf("cloneLocks holds %T, want chan struct{}", held)
	}
	lock <- struct{}{}
	t.Cleanup(func() { <-lock })
	r := &Runner{WorktreeRemoveLimit: 2 * time.Second}

	// When the run's worktree is removed
	r.removeRunWorktree(ctx, clone, worktreeDir, slog.New(slog.DiscardHandler))

	// Then the worktree is gone
	if _, err := os.Stat(worktreeDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree error = %v, want it gone", err)
	}
}
