package runner_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

func TestRemoveRunWorktree_RemovesTheWorktreeWhenAnotherRunHoldsTheCloneBeyondTheLimit(t *testing.T) {
	t.Parallel()

	// Given a run's worktree in a clone whose git calls another run holds past the removal's time limit
	ctx := t.Context()
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	worktreeDir := filepath.Join(home, "checkouts", "G-3")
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
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: 2 * time.Second}

	// When the run's worktree is removed
	err = f.Release(ctx, runner.FolderRequest{Repo: "o/r", Ref: "G-3", RunID: 1}, false)
	// Then the worktree is gone
	if err != nil {
		t.Errorf("release = %v, want nil", err)
	}
	if _, err := os.Stat(worktreeDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree error = %v, want it gone", err)
	}
}
