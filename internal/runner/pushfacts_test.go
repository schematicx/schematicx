package runner_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/runner"
)

// checkoutWithOrigin makes the work item ref's worktree a clone of a bare origin whose main has one commit with a.txt,
// with main checked out, and gives its folders.
func checkoutWithOrigin(t *testing.T, ref string) (*runner.Folders, string) {
	t.Helper()
	origin, seed, home := t.TempDir(), t.TempDir(), t.TempDir()
	gitIn(t, origin, []string{"init", "--quiet", "--bare", "-b", "main"})
	gitIn(t, seed, []string{"init", "--quiet", "-b", "main"})
	writeFile(t, filepath.Join(seed, "a.txt"), "a\n")
	gitIn(t, seed, []string{"add", "a.txt"}, append(commitArgs, "init"),
		[]string{"push", "--quiet", origin, "main"})
	f := &runner.Folders{Home: home}
	dir := f.Path(ref, 0)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, home, []string{"clone", "--quiet", origin, dir})
	return f, dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckedOutRef_IsTheBranchCheckedOutInTheWorktree(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on the branch feature
	f, dir := checkoutWithOrigin(t, "G-10")
	gitIn(t, dir, []string{"checkout", "--quiet", "-b", "feature"})

	// When reading the checked-out ref
	got, err := f.CheckedOutRef(t.Context(), "G-10", 0)
	// Then it is the branch's full name
	if err != nil {
		t.Fatalf("checked-out ref: %v", err)
	}
	if got != "refs/heads/feature" {
		t.Errorf("checked-out ref = %q, want refs/heads/feature", got)
	}
}

func TestCheckedOutRef_FailsWithGitsMessageOnADetachedHead(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree with a detached HEAD
	f, dir := checkoutWithOrigin(t, "G-11")
	gitIn(t, dir, []string{"checkout", "--quiet", "--detach"})

	// When reading the checked-out ref
	_, err := f.CheckedOutRef(t.Context(), "G-11", 0)

	// Then it fails with git's message
	if err == nil || !strings.Contains(err.Error(), "not a symbolic ref") {
		t.Errorf("checked-out ref error = %v, want git's \"not a symbolic ref\"", err)
	}
}

func TestCommitCount_CountsTheCommitsInTheRange(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree two commits beyond origin/main
	f, dir := checkoutWithOrigin(t, "G-12")
	gitIn(t, dir, append(commitArgs, "one"), append(commitArgs, "two"))

	// When counting the commits beyond origin/main
	got, err := f.CommitCount(t.Context(), "G-12", 0, "origin/main..HEAD")
	// Then there are two
	if err != nil {
		t.Fatalf("commit count: %v", err)
	}
	if got != 2 {
		t.Errorf("commit count = %d, want 2", got)
	}
}

func TestCommitCount_CountsTheCommitsWhenGitWarnsOfAnAmbiguousRef(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree one commit beyond origin/main, with a local branch origin/main at the same base
	f, dir := checkoutWithOrigin(t, "G-26")
	gitIn(t, dir, []string{"branch", "origin/main", "refs/remotes/origin/main"}, append(commitArgs, "one"))

	// When counting the commits beyond origin/main
	got, err := f.CommitCount(t.Context(), "G-26", 0, "origin/main..HEAD")
	// Then there is one
	if err != nil {
		t.Fatalf("commit count: %v", err)
	}
	if got != 1 {
		t.Errorf("commit count = %d, want 1", got)
	}
}

func TestCommitCount_FailsWithGitsMessageForAnUnknownRevision(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree whose origin has no branch gone
	f, _ := checkoutWithOrigin(t, "G-13")

	// When counting the commits beyond origin/gone
	_, err := f.CommitCount(t.Context(), "G-13", 0, "origin/gone..HEAD")

	// Then it fails with git's message
	if err == nil || !strings.Contains(err.Error(), "origin/gone") {
		t.Errorf("commit count error = %v, want git's message naming origin/gone", err)
	}
}

func TestDiff_IsTheChangeSinceOriginsBase(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree with a commit changing a.txt beyond origin/main
	f, dir := checkoutWithOrigin(t, "G-14")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\nb\n")
	gitIn(t, dir, []string{"add", "a.txt"}, append(commitArgs, "add b"))

	// When reading the diff and its stat against main
	diff, err := f.Diff(t.Context(), "G-14", 0, "main")
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	stat, err := f.DiffStat(t.Context(), "G-14", 0, "main")
	if err != nil {
		t.Fatalf("diff stat: %v", err)
	}

	// Then the diff adds the line and the stat names the file
	if !strings.Contains(diff, "\n+b\n") {
		t.Errorf("diff = %q, want it to add the line b", diff)
	}
	if !strings.Contains(stat, "a.txt | 1 +") {
		t.Errorf("stat = %q, want a.txt with one line added", stat)
	}
}

func TestDiff_FailsWithGitsMessageForABaseOriginLacks(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree whose origin has no branch gone
	f, _ := checkoutWithOrigin(t, "G-15")

	// When reading the diff and its stat against gone
	_, diffErr := f.Diff(t.Context(), "G-15", 0, "gone")
	_, statErr := f.DiffStat(t.Context(), "G-15", 0, "gone")

	// Then both fail with git's message naming origin/gone
	for name, err := range map[string]error{"diff": diffErr, "diff stat": statErr} {
		if err == nil || !strings.Contains(err.Error(), "origin/gone") {
			t.Errorf("%s error = %v, want git's message naming origin/gone", name, err)
		}
	}
}

// pushFactsCheckout is checkoutWithOrigin for the work item G-30 of acme/widgets, with the branch feature checked out
// and pushed to origin, so a push request for feature into main can be asked.
func pushFactsCheckout(t *testing.T) (*runner.Folders, string, runner.PushRequest) {
	t.Helper()
	f, dir := checkoutWithOrigin(t, "G-30")
	f.Clones = []runner.Clone{{Repo: "acme/widgets", Path: dir}}
	gitIn(t, dir, []string{"checkout", "--quiet", "-b", "feature"}, []string{"push", "--quiet", "origin", "feature"})
	return f, dir, runner.PushRequest{Repo: "acme/widgets", Ref: "G-30", Branch: "feature", Base: "main"}
}

func TestPushFacts_ShowAWorktreeWithUncommittedChanges(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on feature with a.txt changed and not committed
	f, dir, req := pushFactsCheckout(t)
	writeFile(t, filepath.Join(dir, "a.txt"), "changed\n")

	// When reading its push facts
	got, err := f.PushFacts(t.Context(), req)
	// Then they show the changes on feature
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	if !got.Changed || got.ChangesError != "" || got.CheckedOutRef != "refs/heads/feature" {
		t.Errorf("push facts = %+v, want changes on refs/heads/feature", got)
	}
}

func TestPushFacts_ShowAWorktreeOnAnotherBranch(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on other, not on feature
	f, dir, req := pushFactsCheckout(t)
	gitIn(t, dir, []string{"checkout", "--quiet", "-b", "other"})

	// When reading its push facts for feature
	got, err := f.PushFacts(t.Context(), req)
	// Then the checked-out ref is other's
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	if got.CheckedOutRef != "refs/heads/other" || got.CheckedOutRefError != "" {
		t.Errorf("push facts = %+v, want refs/heads/other checked out", got)
	}
}

func TestPushFacts_ShowADetachedHeadAsAReadError(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree with a detached HEAD
	f, dir, req := pushFactsCheckout(t)
	gitIn(t, dir, []string{"checkout", "--quiet", "--detach"})

	// When reading its push facts
	got, err := f.PushFacts(t.Context(), req)
	// Then the checked-out ref's error is git's message
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	if !strings.Contains(got.CheckedOutRefError, "not a symbolic ref") {
		t.Errorf("checked-out ref error = %q, want git's \"not a symbolic ref\"", got.CheckedOutRefError)
	}
}

func TestPushFacts_ShowABranchWithNoNewCommits(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on feature, at origin/main and pushed
	f, dir, req := pushFactsCheckout(t)

	// When reading its push facts
	got, err := f.PushFacts(t.Context(), req)
	// Then no commit is beyond origin/main or unpushed, and HEAD is main's commit
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	want := runner.PushFacts{CheckedOutRef: "refs/heads/feature", Head: gitIn(t, dir, []string{"rev-parse", "refs/remotes/origin/main"})}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("push facts (-want +got):\n%s", diff)
	}
}

func TestPushFacts_CountCommitsBeyondTheBaseAndNotPushed(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on feature with two commits beyond origin/main, one of them pushed
	f, dir, req := pushFactsCheckout(t)
	gitIn(t, dir, append(commitArgs, "one"), []string{"push", "--quiet", "origin", "feature"}, append(commitArgs, "two"))

	// When reading its push facts
	got, err := f.PushFacts(t.Context(), req)
	// Then two commits are beyond origin/main, one is not pushed, and HEAD is the last
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	want := runner.PushFacts{CheckedOutRef: "refs/heads/feature", AheadOfBase: 2, Unpushed: 1, Head: gitIn(t, dir, []string{"rev-parse", "HEAD"})}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("push facts (-want +got):\n%s", diff)
	}
}

func TestPushFacts_ShowABranchOriginLacksAsAReadError(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree on fresh, which origin does not have
	f, dir, req := pushFactsCheckout(t)
	gitIn(t, dir, []string{"checkout", "--quiet", "-b", "fresh"})
	req.Branch = "fresh"

	// When reading its push facts for fresh
	got, err := f.PushFacts(t.Context(), req)
	// Then the unpushed count's error names origin/fresh
	if err != nil {
		t.Fatalf("push facts: %v", err)
	}
	if !strings.Contains(got.UnpushedError, "origin/fresh") {
		t.Errorf("unpushed error = %q, want git's message naming origin/fresh", got.UnpushedError)
	}
}

func TestPushFacts_FailsForARepoWithNoClone(t *testing.T) {
	t.Parallel()

	// Given folders with a clone of acme/widgets only
	f, _, req := pushFactsCheckout(t)
	req.Repo = "acme/other"

	// When reading push facts for acme/other
	_, err := f.PushFacts(t.Context(), req)

	// Then it fails as having no clone
	if !errors.Is(err, runner.ErrNoClone) {
		t.Errorf("push facts error = %v, want ErrNoClone", err)
	}
}
