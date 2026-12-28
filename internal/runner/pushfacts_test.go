package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
