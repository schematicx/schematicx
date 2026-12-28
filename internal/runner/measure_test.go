package runner_test

import (
	"errors"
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

func TestWithCloneLock_HoldsTheClonesLockWhileTheFunctionRuns(t *testing.T) {
	t.Parallel()

	// Given a clone of G/repo
	f, clone := clonedRepo(t)

	// When another lock of the clone is tried while a function runs under WithCloneLock
	var tried error
	err := f.WithCloneLock(t.Context(), "G/repo", func() error {
		unlock, err := worktree.LockCloneWithin(t.Context(), clone, 50*time.Millisecond)
		if err == nil {
			unlock()
		}
		tried = err
		return nil
	})
	// Then that lock waits for it and gives up
	if err != nil {
		t.Fatalf("with clone lock: %v", err)
	}
	if !errors.Is(tried, worktree.ErrCloneBusy) {
		t.Errorf("lock while held = %v, want %v", tried, worktree.ErrCloneBusy)
	}
}

func TestWithCloneLock_ReturnsTheFunctionsError(t *testing.T) {
	t.Parallel()

	// Given a clone of G/repo and a function that fails
	f, _ := clonedRepo(t)
	failure := errors.New("measure failed")

	// When running it under the clone's lock
	err := f.WithCloneLock(t.Context(), "G/repo", func() error { return failure })

	// Then its error comes back
	if !errors.Is(err, failure) {
		t.Errorf("err = %v, want %v", err, failure)
	}
}

func TestOriginHead_IsTheBranchOriginHEADPointsAt(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin/HEAD points at origin/main
	f, _ := clonedRepo(t)

	// When reading origin/HEAD
	branch, err := f.OriginHead(t.Context(), "G/repo")
	// Then it names main
	if err != nil {
		t.Fatalf("origin head: %v", err)
	}
	if branch != "main" {
		t.Errorf("branch = %q, want main", branch)
	}
}

func TestOriginHead_FailsWhenOriginHEADIsNotSet(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin/HEAD was removed
	f, clone := clonedRepo(t)
	gitIn(t, clone, []string{"remote", "set-head", "origin", "-d"})

	// When reading origin/HEAD
	_, err := f.OriginHead(t.Context(), "G/repo")

	// Then it fails
	if err == nil {
		t.Error("origin head without origin/HEAD: no error")
	}
}

func TestFirstParentLog_ListsTheFirstParentCommitsOfTheRef(t *testing.T) {
	t.Parallel()

	// Given a clone whose main has a merge of a side branch with its own commit
	f, clone := clonedRepo(t)
	gitIn(t, clone, []string{"checkout", "--quiet", "-b", "side"}, append(commitArgs, "side work"),
		[]string{"checkout", "--quiet", "main"}, append(commitArgs, "main work"),
		[]string{
			"-c", "user.name=test", "-c", "user.email=test@example.com", "merge", "--quiet", "--no-ff",
			"-m", "Merge side (#7)", "side",
		})

	// When reading main's first-parent log
	log, err := f.FirstParentLog(t.Context(), "G/repo", "refs/heads/main")
	// Then it holds each first-parent commit's hash, committer date and subject, newest first, and not the side's
	if err != nil {
		t.Fatalf("first-parent log: %v", err)
	}
	var subjects []string
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		fields := strings.Split(line, "\x1f")
		if len(fields) != 3 {
			t.Fatalf("log line %q has %d fields, want 3", line, len(fields))
		}
		if _, err := time.Parse(time.RFC3339, fields[1]); err != nil {
			t.Errorf("committer date %q: %v", fields[1], err)
		}
		subjects = append(subjects, fields[2])
	}
	if diff := cmp.Diff([]string{"Merge side (#7)", "main work", "init"}, subjects); diff != "" {
		t.Errorf("subjects (-want +got):\n%s", diff)
	}
}

func TestCommitDiff_IsTheCommitsChangesIgnoringWhitespace(t *testing.T) {
	t.Parallel()

	// Given a clone with a commit that adds a line and only re-indents another
	f, clone := clonedRepo(t)
	writeFile(t, filepath.Join(clone, "a.txt"), "keep\n")
	gitIn(t, clone, []string{"add", "a.txt"}, append(commitArgs, "add a"))
	writeFile(t, filepath.Join(clone, "a.txt"), "  keep\nnew\n")
	gitIn(t, clone, []string{"add", "a.txt"}, append(commitArgs, "change a"))
	commit := gitIn(t, clone, []string{"rev-parse", "HEAD"})

	// When reading that commit's diff
	diff, err := f.CommitDiff(t.Context(), "G/repo", commit)
	// Then it adds the new line and leaves the re-indented one out
	if err != nil {
		t.Fatalf("commit diff: %v", err)
	}
	var changed []string
	for line := range strings.SplitSeq(diff, "\n") {
		if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) &&
			!strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") {
			changed = append(changed, line)
		}
	}
	if diff := cmp.Diff([]string{"+new"}, changed); diff != "" {
		t.Errorf("changed lines (-want +got):\n%s", diff)
	}
}
