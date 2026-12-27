package run

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/worktree"
)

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
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		t.Fatalf("lock clone: %v", err)
	}
	t.Cleanup(unlock)
	r := &Runner{WorktreeRemoveLimit: 2 * time.Second}

	// When the run's worktree is removed
	r.removeRunWorktree(ctx, clone, worktreeDir, slog.New(slog.DiscardHandler))

	// Then the worktree is gone
	if _, err := os.Stat(worktreeDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree error = %v, want it gone", err)
	}
}
