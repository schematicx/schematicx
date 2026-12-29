package runner_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// originWithMain makes a bare origin with one commit on main and returns its path.
func originWithMain(t *testing.T) string {
	t.Helper()
	origin, seed := t.TempDir(), t.TempDir()
	gitIn(t, origin, []string{"init", "--quiet", "--bare", "--initial-branch=main"})
	gitIn(t, seed, []string{"init", "--quiet", "--initial-branch=main"}, append(commitArgs, "init"),
		[]string{"push", "--quiet", origin, "main"})
	return origin
}

func TestPrepare_MakesAFirstVisitsBranchFromTheInjectedDefaultBranchTheInjectedFetchBrought(t *testing.T) {
	t.Parallel()

	// Given origin, a mirror whose main is one commit ahead, a fetch that brings the mirror's main in as
	// origin/trunk, and a default-branch read that names trunk
	origin := originWithMain(t)
	mirror, ahead := t.TempDir(), t.TempDir()
	gitIn(t, mirror, []string{"clone", "--quiet", "--bare", origin, "."})
	fetched := gitIn(t, ahead, []string{"clone", "--quiet", mirror, "."}, append(commitArgs, "only in the mirror"),
		[]string{"push", "--quiet", "origin", "main"}, []string{"rev-parse", "HEAD"})
	fetch := func(ctx context.Context, clone, _ string, _ time.Duration, _ ...string) (string, error) {
		return worktree.Git(ctx, clone, "fetch", "--quiet", mirror, "+refs/heads/main:refs/remotes/origin/trunk")
	}
	defaultBranch := func(context.Context, string, string) (string, error) { return "trunk", nil }
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin}},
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

	// Given origin and Folders with a fetch but no default-branch read
	origin := originWithMain(t)
	fetch := func(context.Context, string, string, time.Duration, ...string) (string, error) { return "", nil }
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin}},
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

	// Given origin and a fetch that fails with git's message
	origin := originWithMain(t)
	fetch := func(context.Context, string, string, time.Duration, ...string) (string, error) {
		return "fatal: could not read from remote repository\n", errors.New("git fetch: exit status 128")
	}
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin}},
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

func TestPrepare_ReachesOriginWithTheRunsKey(t *testing.T) {
	t.Parallel()

	// Given origin, and a fetch and a default-branch read that origin answers only for run 1's key
	origin := originWithMain(t)
	const key = "Basic run-1-key"
	refused := errors.New("the requested URL returned error: 403")
	fetch := func(ctx context.Context, clone, authorization string, _ time.Duration, _ ...string) (string, error) {
		if authorization != key {
			return "", refused
		}
		return worktree.Git(ctx, clone, "fetch", "--quiet", "origin")
	}
	defaultBranch := func(_ context.Context, _, authorization string) (string, error) {
		if authorization != key {
			return "", refused
		}
		return "main", nil
	}
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch, DefaultBranch: defaultBranch,
		Authorization: "Basic runner-key",
	}

	// When run 1 prepares the work item's worktree on a new branch with its key
	_, err := f.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work", Authorization: key,
	})
	// Then the worktree is there
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !f.Exists("G-5", 0) {
		t.Error("no worktree, want one")
	}
}
