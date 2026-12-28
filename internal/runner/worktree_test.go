package runner_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// cloneOfOrigin makes a bare origin with one commit on main and a clone of it, and returns both paths.
func cloneOfOrigin(t *testing.T) (clone, origin string) {
	t.Helper()
	origin, seed, clone := t.TempDir(), t.TempDir(), t.TempDir()
	gitIn(t, origin, []string{"init", "--quiet", "--bare", "--initial-branch=main"})
	gitIn(t, seed, []string{"init", "--quiet", "--initial-branch=main"}, append(commitArgs, "init"),
		[]string{"push", "--quiet", origin, "main"})
	gitIn(t, clone, []string{"clone", "--quiet", origin, "."})
	return clone, origin
}

func TestPrepare_MakesAFirstVisitsBranchFromTheInjectedDefaultBranchTheInjectedFetchBrought(t *testing.T) {
	t.Parallel()

	// Given a clone of origin, a mirror whose main is one commit ahead, a fetch that brings the mirror's main in as
	// origin/trunk, and a default-branch read that names trunk
	clone, origin := cloneOfOrigin(t)
	mirror, ahead := t.TempDir(), t.TempDir()
	gitIn(t, mirror, []string{"clone", "--quiet", "--bare", origin, "."})
	fetched := gitIn(t, ahead, []string{"clone", "--quiet", mirror, "."}, append(commitArgs, "only in the mirror"),
		[]string{"push", "--quiet", "origin", "main"}, []string{"rev-parse", "HEAD"})
	fetch := func(ctx context.Context, clone string, _ time.Duration, _ ...string) (string, error) {
		return worktree.Git(ctx, clone, "fetch", "--quiet", mirror, "+refs/heads/main:refs/remotes/origin/trunk")
	}
	defaultBranch := func(context.Context, string) (string, error) { return "trunk", nil }
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", Path: clone}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch, DefaultBranch: defaultBranch,
	}

	// When the work item's first run prepares its worktree on a new branch
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work"})
	// Then the branch starts at the commit the fetch brought into the branch the read named
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got := gitIn(t, f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != fetched {
		t.Errorf("HEAD = %s, want the fetched %s", got, fetched)
	}
}

func TestPrepare_FailsWhenNoDefaultBranchReadIsSet(t *testing.T) {
	t.Parallel()

	// Given a clone of origin and Folders with a fetch but no default-branch read
	clone, _ := cloneOfOrigin(t)
	fetch := func(context.Context, string, time.Duration, ...string) (string, error) { return "", nil }
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", Path: clone}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
	}

	// When the work item's first run prepares its worktree on a new branch
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work"})

	// Then the add step fails with ErrNoDefaultBranch and no worktree is left
	var prepareErr *runner.PrepareError
	if !errors.As(err, &prepareErr) || prepareErr.Step != runner.StepAdd || !errors.Is(err, runner.ErrNoDefaultBranch) {
		t.Fatalf("prepare error = %v, want an add step failing with ErrNoDefaultBranch", err)
	}
	if f.Exists("G-5", 0) {
		t.Error("the worktree is there, want none")
	}
}

func TestPrepare_FailsWithGitsOutputWhenTheFetchFails(t *testing.T) {
	t.Parallel()

	// Given a clone of origin and a fetch that fails with git's message
	clone, _ := cloneOfOrigin(t)
	fetch := func(context.Context, string, time.Duration, ...string) (string, error) {
		return "fatal: could not read from remote repository\n", errors.New("git fetch: exit status 128")
	}
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", Path: clone}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
	}

	// When the work item's first run prepares its worktree on a new branch
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work"})

	// Then the add step fails with git's message
	var prepareErr *runner.PrepareError
	if !errors.As(err, &prepareErr) {
		t.Fatalf("prepare error = %v, want a *PrepareError", err)
	}
	if prepareErr.Step != runner.StepAdd || prepareErr.FirstLine != "fatal: could not read from remote repository" {
		t.Errorf("prepare error = %s %q, want add with git's message", prepareErr.Step, prepareErr.FirstLine)
	}
}
