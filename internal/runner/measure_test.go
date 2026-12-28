package runner_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// clonedRepo is a clone, made by git clone from a local origin with one commit on main, as Folders' only clone of
// G/repo.
func clonedRepo(t *testing.T) (*runner.Folders, string) {
	t.Helper()
	origin, clone := t.TempDir(), filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, []string{"init", "--quiet", "-b", "main"}, append(commitArgs, "init"))
	gitIn(t, t.TempDir(), []string{"clone", "--quiet", origin, clone})
	return &runner.Folders{Home: t.TempDir(), Clones: []runner.Clone{{Repo: "G/repo", Path: clone}}}, clone
}

func TestFindBranch_IsTheWorkItemsBranchInTheReposClone(t *testing.T) {
	t.Parallel()

	// Given a clone of G/repo with the work item G-3's branch
	f, clone := clonedRepo(t)
	gitIn(t, clone, []string{"branch", "schematicx/G-3-work"})

	// When finding G-3's branch in g/repo
	branch, err := f.FindBranch(t.Context(), "g/repo", "G-3")
	// Then it is the clone's branch
	if err != nil {
		t.Fatalf("find branch: %v", err)
	}
	if branch != "schematicx/G-3-work" {
		t.Errorf("branch = %q, want schematicx/G-3-work", branch)
	}
}

func TestFindBranch_FailsForARepoWithoutAClone(t *testing.T) {
	t.Parallel()

	// Given folders with a clone of G/repo only
	f, _ := clonedRepo(t)

	// When finding a branch in G/other
	_, err := f.FindBranch(t.Context(), "G/other", "G-3")

	// Then it fails
	if err == nil {
		t.Error("find branch in a repo without a clone: no error")
	}
}

// measuredAt is the committer date of the squash commits pushSquash makes, two hours east of UTC.
const measuredAt = "2026-12-15T10:30:00+02:00"

// measuredRepo is a clone of G/repo whose origin is a local repo with one commit on main, as Folders' only clone,
// fetching from origin as the gateway does, and origin's path.
func measuredRepo(t *testing.T) (f *runner.Folders, clone, origin string) {
	t.Helper()
	f, clone = clonedRepo(t)
	origin = gitIn(t, clone, []string{"remote", "get-url", "origin"})
	gitIn(t, origin, []string{"config", "receive.denyCurrentBranch", "ignore"})
	f.Fetch = func(ctx context.Context, clone string, limit time.Duration, refspecs ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
	}
	return f, clone, origin
}

// pushSquash commits content as a.txt to origin's main with subject and the committer date measuredAt, in a checkout
// of its own, and returns the commit.
func pushSquash(t *testing.T, origin, subject, content string) string {
	t.Helper()
	work := t.TempDir()
	gitIn(t, work, []string{"clone", "--quiet", origin, "."})
	writeFile(t, filepath.Join(work, "a.txt"), content)
	gitIn(t, work, []string{"add", "-A"})
	commit := exec.CommandContext(t.Context(), "git", "-C", work, "-c", "user.name=test", "-c",
		"user.email=test@example.com", "commit", "--quiet", "-m", subject)
	commit.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+measuredAt)
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	gitIn(t, work, []string{"push", "--quiet", "origin", "HEAD:main"})
	return gitIn(t, work, []string{"rev-parse", "HEAD"})
}

// changedLines are the added and deleted lines of a unified diff.
func changedLines(diff string) []string {
	var changed []string
	for line := range strings.SplitSeq(diff, "\n") {
		if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) &&
			!strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") {
			changed = append(changed, line)
		}
	}
	return changed
}

func TestMeasureMerged_AnswersTheSquashCommitsOfThePRsOnOriginsDefaultBranch(t *testing.T) {
	t.Parallel()

	// Given a clone of G/repo whose origin's main got the squash commit of PR #3 after the clone was made
	f, _, origin := measuredRepo(t)
	commit := pushSquash(t, origin, "Add a (#3)", "a\n")

	// When measuring PRs #3 and #9 of g/repo
	measured, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "g/repo", Numbers: []int{3, 9}})
	// Then the answer is #3's squash commit on the fetched main, its title, merged-at in UTC and diff, and no #9
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if len(measured.PullRequests) == 1 {
		if diff := cmp.Diff([]string{"+a"}, changedLines(measured.PullRequests[0].Diff)); diff != "" {
			t.Errorf("changed lines (-want +got):\n%s", diff)
		}
		measured.PullRequests[0].Diff = ""
	}
	want := runner.Measured{
		Branch: "main",
		PullRequests: []runner.MeasuredPullRequest{{
			Number: 3, MergeCommit: commit, Title: "Add a", MergedAt: time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC),
		}},
	}
	if diff := cmp.Diff(want, measured); diff != "" {
		t.Errorf("measured (-want +got):\n%s", diff)
	}
}

func TestMeasureMerged_LeavesWhitespaceChangesOutOfTheDiff(t *testing.T) {
	t.Parallel()

	// Given PR #3 adding a line, then PR #4 adding one and only re-indenting another, squash-merged on origin's main
	f, _, origin := measuredRepo(t)
	pushSquash(t, origin, "Add a (#3)", "keep\n")
	pushSquash(t, origin, "Change a (#4)", "  keep\nnew\n")

	// When measuring PR #4
	measured, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/repo", Numbers: []int{4}})
	// Then its diff adds the new line and leaves the re-indented one out
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if len(measured.PullRequests) != 1 {
		t.Fatalf("pull requests = %+v, want #4 only", measured.PullRequests)
	}
	if diff := cmp.Diff([]string{"+new"}, changedLines(measured.PullRequests[0].Diff)); diff != "" {
		t.Errorf("changed lines (-want +got):\n%s", diff)
	}
}

func TestMeasureMerged_HoldsTheClonesLockWhileFetching(t *testing.T) {
	t.Parallel()

	// Given a clone of G/repo whose fetch tries the clone's lock
	f, clone, _ := measuredRepo(t)
	var tried error
	f.Fetch = func(ctx context.Context, _ string, _ time.Duration, _ ...string) (string, error) {
		unlock, err := worktree.LockCloneWithin(ctx, clone, 50*time.Millisecond)
		if err == nil {
			unlock()
		}
		tried = err
		return "", nil
	}

	// When measuring a PR
	_, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/repo", Numbers: []int{3}})
	// Then the fetch's lock waited for the measuring's and gave up
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if !errors.Is(tried, worktree.ErrCloneBusy) {
		t.Errorf("lock while measuring = %v, want %v", tried, worktree.ErrCloneBusy)
	}
}

func TestMeasureMerged_SaysOriginHEADIsUnsetWhenNoDefaultBranchIsGiven(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin/HEAD was removed, and PR #3 squash-merged on origin's main
	f, clone, origin := measuredRepo(t)
	gitIn(t, clone, []string{"remote", "set-head", "origin", "-d"})
	pushSquash(t, origin, "Add a (#3)", "a\n")

	// When measuring PR #3 with no default branch to fall back to
	measured, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/repo", Numbers: []int{3}})
	// Then the answer says origin/HEAD is unset and measures nothing
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if diff := cmp.Diff(runner.Measured{OriginHeadUnset: true}, measured); diff != "" {
		t.Errorf("measured (-want +got):\n%s", diff)
	}
}

func TestMeasureMerged_MeasuresTheGivenDefaultBranchWhenOriginHEADIsUnset(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin/HEAD was removed, and PR #3 squash-merged on origin's main
	f, clone, origin := measuredRepo(t)
	gitIn(t, clone, []string{"remote", "set-head", "origin", "-d"})
	commit := pushSquash(t, origin, "Add a (#3)", "a\n")

	// When measuring PR #3 falling back to main
	measured, err := f.MeasureMerged(t.Context(),
		runner.MeasureRequest{Repo: "G/repo", Numbers: []int{3}, DefaultBranch: "main"})
	// Then main is fetched and measured
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if measured.Branch != "main" || len(measured.PullRequests) != 1 || measured.PullRequests[0].MergeCommit != commit {
		t.Errorf("measured = %+v, want #3 at %s on main", measured, commit)
	}
}

func TestMeasureMerged_MeasuresWithWhatTheCloneHasWhenTheFetchFails(t *testing.T) {
	t.Parallel()

	// Given PR #3 squash-merged on origin's main and fetched into the clone, and a fetch that fails
	f, clone, origin := measuredRepo(t)
	commit := pushSquash(t, origin, "Add a (#3)", "a\n")
	gitIn(t, clone, []string{"fetch", "--quiet", "origin"})
	f.Fetch = func(context.Context, string, time.Duration, ...string) (string, error) {
		return "fatal: origin is gone\n", errors.New("exit status 128")
	}

	// When measuring PR #3
	measured, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/repo", Numbers: []int{3}})
	// Then the answer has the fetch's failure and #3 at the commit the clone has
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	if measured.FetchFailure != "fatal: origin is gone" {
		t.Errorf("fetch failure = %q, want git's first line", measured.FetchFailure)
	}
	if len(measured.PullRequests) != 1 || measured.PullRequests[0].MergeCommit != commit {
		t.Errorf("pull requests = %+v, want #3 at %s", measured.PullRequests, commit)
	}
}

func TestMeasureMerged_AnswersAFailedDiffForItsPROnly(t *testing.T) {
	t.Parallel()

	// Given origin's main starting over at a root commit of PR #2, which has no parent to diff against, then PR #3
	f, _, origin := measuredRepo(t)
	work := t.TempDir()
	gitIn(t, work, []string{"init", "--quiet", "-b", "main"}, append(commitArgs, "Start (#2)"),
		[]string{"push", "--quiet", "--force", origin, "main"})
	pushSquash(t, origin, "Add a (#3)", "a\n")

	// When measuring PRs #2 and #3
	measured, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/repo", Numbers: []int{2, 3}})
	// Then #2 has a failure and #3 its diff
	if err != nil {
		t.Fatalf("measure merged: %v", err)
	}
	byNumber := map[int]runner.MeasuredPullRequest{}
	for _, pr := range measured.PullRequests {
		byNumber[pr.Number] = pr
	}
	if byNumber[2].Failure == "" {
		t.Errorf("#2 = %+v, want a failed diff", byNumber[2])
	}
	if byNumber[3].Failure != "" || byNumber[3].Diff == "" {
		t.Errorf("#3 = %+v, want its diff", byNumber[3])
	}
}

func TestMeasureMerged_FailsForARepoWithoutAClone(t *testing.T) {
	t.Parallel()

	// Given folders with a clone of G/repo only
	f, _, _ := measuredRepo(t)

	// When measuring a PR of G/other
	_, err := f.MeasureMerged(t.Context(), runner.MeasureRequest{Repo: "G/other", Numbers: []int{3}})

	// Then it fails
	if err == nil {
		t.Error("measure in a repo without a clone: no error")
	}
}
