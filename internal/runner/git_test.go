package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/runner"
)

func TestHasChanges_ReportsWhetherTheWorktreeHoldsChanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		dirty bool
	}{
		{"clean", false},
		{"with an untracked file", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given the work item's worktree, clean or with an untracked file
			home := t.TempDir()
			dir := filepath.Join(home, "checkouts", "G-1")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			gitIn(t, dir, []string{"init", "--quiet"}, append(commitArgs, "init"))
			if tc.dirty {
				if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			f := &runner.Folders{Home: home}

			// When asking whether it has changes
			changed, err := f.HasChanges(t.Context(), "G-1", 0)
			// Then it says so
			if err != nil {
				t.Fatalf("has changes: %v", err)
			}
			if changed != tc.dirty {
				t.Errorf("changed = %v, want %v", changed, tc.dirty)
			}
		})
	}
}

// notACheckout makes dir a folder whose .git points nowhere, so git refuses it even inside another repository.
func notACheckout(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHasChanges_FailsForAFolderThatIsNoGitCheckout(t *testing.T) {
	t.Parallel()

	// Given a spawn's folder that is no git checkout
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	notACheckout(t, f.Path("G-2", 4))

	// When asking whether it has changes
	_, err := f.HasChanges(t.Context(), "G-2", 4)

	// Then it fails
	if err == nil {
		t.Fatal("has changes error = nil, want one")
	}
}

func TestHead_IsTheCommitCheckedOutInTheWorktree(t *testing.T) {
	t.Parallel()

	// Given a spawn's checkout with one commit
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	dir := f.Path("G-3", 5)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := gitIn(t, dir, []string{"init", "--quiet"}, append(commitArgs, "init"), []string{"rev-parse", "HEAD"})

	// When reading its head
	got, err := f.Head(t.Context(), "G-3", 5)
	// Then it is that commit
	if err != nil {
		t.Fatalf("head: %v", err)
	}
	if got != want {
		t.Errorf("head = %q, want %q", got, want)
	}
}

func TestHead_FailsForAFolderThatIsNoGitCheckout(t *testing.T) {
	t.Parallel()

	// Given the work item's folder that is no git checkout
	home := t.TempDir()
	f := &runner.Folders{Home: home}
	notACheckout(t, f.Path("G-4", 0))

	// When reading its head
	_, err := f.Head(t.Context(), "G-4", 0)

	// Then it fails
	if err == nil {
		t.Fatal("head error = nil, want one")
	}
}

// subtaskCommits makes a clone whose branch schematicx/G-7-work has commits with Subtask trailers #2 and #5.
func subtaskCommits(t *testing.T, clone string) string {
	t.Helper()
	gitIn(t, clone, []string{"init", "--quiet"}, append(commitArgs, "init"),
		[]string{"checkout", "--quiet", "-b", "schematicx/G-7-work"},
		append(commitArgs, "first", "-m", "Subtask: #2"),
		append(commitArgs, "plain"),
		append(commitArgs, "second", "-m", "Subtask: #5"),
		[]string{"checkout", "--quiet", "--detach"})
	return clone
}

func TestMergedSubtasks_ReadsTheTrailersOfTheBranchInTheWorktree(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree of a clone whose branch names sub-issues 2 and 5, and no clone in the config
	home := t.TempDir()
	clone := subtaskCommits(t, runnerClonePath(t, home, "o/r"))
	f := &runner.Folders{Home: home}
	gitIn(t, clone, []string{"worktree", "add", "--quiet", "--detach", f.Path("G-7", 0)})

	// When reading the merged sub-issues
	got, err := f.MergedSubtasks(t.Context(), "o/r", "G-7", 0)
	// Then they are 2 and 5
	if err != nil {
		t.Fatalf("merged subtasks: %v", err)
	}
	if diff := cmp.Diff(map[int]bool{2: true, 5: true}, got); diff != "" {
		t.Errorf("merged subtasks (-want +got):\n%s", diff)
	}
}

func TestMergedSubtasks_ReadsTheCloneWhenTheWorktreeIsGone(t *testing.T) {
	t.Parallel()

	// Given a clone whose branch names sub-issues 2 and 5, and no worktree of spawn 9
	home := t.TempDir()
	subtaskCommits(t, runnerClonePath(t, home, "o/r"))
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}}

	// When reading the merged sub-issues of spawn 9
	got, err := f.MergedSubtasks(t.Context(), "O/R", "G-7", 9)
	// Then they are 2 and 5
	if err != nil {
		t.Fatalf("merged subtasks: %v", err)
	}
	if diff := cmp.Diff(map[int]bool{2: true, 5: true}, got); diff != "" {
		t.Errorf("merged subtasks (-want +got):\n%s", diff)
	}
}

func TestMergedSubtasks_IsNoneWhenTheBranchIsNotThere(t *testing.T) {
	t.Parallel()

	// Given a clone with no branch of the work item and no worktree
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	gitIn(t, clone, []string{"init", "--quiet"}, append(commitArgs, "init"))
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}}

	// When reading the merged sub-issues
	got, err := f.MergedSubtasks(t.Context(), "o/r", "G-8", 0)

	// Then there are none
	if err != nil || got != nil {
		t.Errorf("merged subtasks = %v, %v, want nil, nil", got, err)
	}
}

func TestDiff_IsTheChangeSinceTheRemoteBaseWhenALocalBranchShadowsIt(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree with a commit changing a.txt beyond origin/main, and a local branch origin/main at it
	f, dir := checkoutWithOrigin(t, "G-27")
	writeFile(t, filepath.Join(dir, "a.txt"), "a\nb\n")
	gitIn(t, dir, []string{"add", "a.txt"}, append(commitArgs, "add b"), []string{"branch", "origin/main"})

	// When reading the diff and its stat against main
	diff, err := f.Diff(t.Context(), "G-27", 0, "main")
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	stat, err := f.DiffStat(t.Context(), "G-27", 0, "main")
	if err != nil {
		t.Fatalf("diff stat: %v", err)
	}

	// Then they show the change against the remote main
	if !strings.Contains(diff, "\n+b\n") {
		t.Errorf("diff = %q, want it to add the line b", diff)
	}
	if !strings.Contains(stat, "a.txt | 1 +") {
		t.Errorf("stat = %q, want a.txt with one line added", stat)
	}
}
