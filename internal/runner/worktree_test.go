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

// madeBranchSetup is a bare origin whose main has one commit and Folders whose only repo o/r fetches from it and names
// main as its default branch, with the runner's clone made by a first visit of another work item.
type madeBranchSetup struct {
	origin, clone string
	f             *runner.Folders
	fetchFails    bool
}

const madeBranch = "schematicx/G-5-work"

// newMadeBranchSetup makes a madeBranchSetup whose origin has madeBranch at a commit after main when pushBranch is set.
func newMadeBranchSetup(t *testing.T, pushBranch bool) *madeBranchSetup {
	t.Helper()
	s := &madeBranchSetup{origin: originWithMain(t)}
	if pushBranch {
		s.push(t, "on the branch")
	}
	fetch := func(ctx context.Context, clone, _ string, _ time.Duration, refspecs ...string) (string, error) {
		if s.fetchFails {
			return "fatal: could not read from remote repository\n", errors.New("git fetch: exit status 128")
		}
		return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
	}
	s.f = &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: s.origin}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
		DefaultBranch: func(context.Context, string, string) (string, error) { return "main", nil },
	}
	if _, err := s.f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-1", RunID: 1, Branch: "schematicx/G-1-work"}); err != nil {
		t.Fatalf("prepare G-1: %v", err)
	}
	clone, ok := s.f.ClonePath("o/r")
	if !ok {
		t.Fatal("no clone path for o/r")
	}
	s.clone = clone
	return s
}

// push adds a commit to origin's madeBranch, making it from main when origin lacks it, and returns the commit.
func (s *madeBranchSetup) push(t *testing.T, message string) string {
	t.Helper()
	elsewhere := t.TempDir()
	gitIn(t, elsewhere, []string{"clone", "--quiet", s.origin, "."})
	if _, err := worktree.Git(t.Context(), elsewhere, "checkout", "--quiet", madeBranch); err != nil {
		gitIn(t, elsewhere, []string{"checkout", "--quiet", "-b", madeBranch})
	}
	return gitIn(t, elsewhere, append(commitArgs, message), []string{"push", "--quiet", "origin", madeBranch},
		[]string{"rev-parse", "HEAD"})
}

func (s *madeBranchSetup) prepareMade(t *testing.T) error {
	t.Helper()
	_, err := s.f.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 2, Branch: madeBranch, BranchMade: true,
	})
	return err
}

func TestPrepare_ChecksOutAMadeBranchAtItsLatestCommitOnOriginWhenTheClonesCopyIsStale(t *testing.T) {
	t.Parallel()

	// Given a runner's clone made while origin's branch was at its first commit, no local branch, and a later commit
	// pushed to origin's branch from elsewhere
	s := newMadeBranchSetup(t, true)
	latest := s.push(t, "pushed from another machine")

	// When the work item's next run prepares its worktree on the branch an earlier run made
	err := s.prepareMade(t)
	// Then the worktree is at the branch's latest commit on origin
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != latest {
		t.Errorf("HEAD = %s, want origin's latest %s", got, latest)
	}
}

func TestPrepare_ChecksOutTheClonesOwnMadeBranchAtItsCommitWhenItIsAheadOfOrigin(t *testing.T) {
	t.Parallel()

	// Given a runner's clone whose local branch is one commit ahead of origin's
	s := newMadeBranchSetup(t, true)
	ahead := gitIn(t, s.clone, []string{
		"-c", "user.name=test", "-c", "user.email=test@example.com", "commit-tree",
		"origin/" + madeBranch + "^{tree}", "-p", "origin/" + madeBranch, "-m", "only in the clone",
	})
	gitIn(t, s.clone, []string{"branch", madeBranch, ahead})

	// When the work item's next run prepares its worktree on the branch an earlier run made
	err := s.prepareMade(t)
	// Then the worktree is at the local branch's commit
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != ahead {
		t.Errorf("HEAD = %s, want the local %s", got, ahead)
	}
}

func TestPrepare_FailsWithGitsFetchMessageAndLeavesNoBranchWhenAMadeBranchsFetchFails(t *testing.T) {
	t.Parallel()

	// Given a runner's clone without the made branch locally and a fetch that now fails with git's message
	s := newMadeBranchSetup(t, true)
	s.fetchFails = true

	// When the work item's next run prepares its worktree on the branch an earlier run made
	err := s.prepareMade(t)

	// Then the add step fails with git's message, and no local branch or worktree is left
	var prepareErr *runner.PrepareError
	if !errors.As(err, &prepareErr) {
		t.Fatalf("prepare error = %v, want a *PrepareError", err)
	}
	if prepareErr.Step != runner.StepAdd || prepareErr.FirstLine != "fatal: could not read from remote repository" {
		t.Errorf("prepare error = %s %q, want add with git's message", prepareErr.Step, prepareErr.FirstLine)
	}
	if has, err := worktree.HasBranch(t.Context(), s.clone, madeBranch); err != nil || has {
		t.Errorf("HasBranch = %v, %v; want false", has, err)
	}
	if s.f.Exists("G-5", 0) {
		t.Error("the worktree is there, want none")
	}
}

func TestPrepare_StartsAMadeBranchOriginLacksFromTheDefaultBranch(t *testing.T) {
	t.Parallel()

	// Given origin without the branch an earlier run made
	s := newMadeBranchSetup(t, false)

	// When the work item's next run prepares its worktree on that branch
	err := s.prepareMade(t)
	// Then the worktree is at origin's main
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	want := gitIn(t, s.origin, []string{"rev-parse", "main"})
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != want {
		t.Errorf("HEAD = %s, want origin's main %s", got, want)
	}
}

func TestPrepare_ChecksOutAMadeBranchFromOriginsCopyWhenALocalBranchSharesItsShortName(t *testing.T) {
	t.Parallel()

	// Given a runner's clone without the made branch locally but with a local branch named origin/<branch> at main
	s := newMadeBranchSetup(t, true)
	latest := s.push(t, "pushed from another machine")
	gitIn(t, s.clone, []string{"branch", "origin/" + madeBranch, "main"})

	// When the work item's next run prepares its worktree on the branch an earlier run made
	err := s.prepareMade(t)
	// Then the worktree is at the branch's latest commit on origin
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != latest {
		t.Errorf("HEAD = %s, want origin's latest %s", got, latest)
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
