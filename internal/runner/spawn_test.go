package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// gitIn runs git in dir with each args in turn and gives the last output, trimmed.
func gitIn(t *testing.T, dir string, argss ...[]string) string {
	t.Helper()
	var out string
	for _, args := range argss {
		var err error
		if out, err = worktree.Git(t.Context(), dir, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return strings.TrimSpace(out)
}

var commitArgs = []string{
	"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet",
	"--allow-empty", "-m",
}

func TestPrepare_StartsAWritingSpawnsBranchAtTheHeadOfItsSpawnersWorktree(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree detached one commit ahead of its branch's head
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	mainLine := filepath.Join(home, "checkouts", "G-5")
	gitIn(t, clone, []string{"init", "--quiet"}, append(commitArgs, "init"),
		[]string{"worktree", "add", "--quiet", "-b", "schematicx/G-5-work", mainLine})
	spawnerHead := gitIn(t, mainLine, []string{"checkout", "--quiet", "--detach"},
		append(commitArgs, "not on the branch"), []string{"rev-parse", "HEAD"})
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: 5 * time.Second}
	branch := factory.SpawnBranchFor("G-5", "implement", 1)

	// When a writing spawn of the main line is prepared
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 7, SpawnRunID: 7, Branch: branch})
	// Then its checkout is on its own branch at the spawner's HEAD
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	checkout := f.Path("G-5", 7)
	if got := gitIn(t, checkout, []string{"rev-parse", "HEAD"}); got != spawnerHead {
		t.Errorf("spawn HEAD = %s, want the spawner's %s", got, spawnerHead)
	}
	if got := gitIn(t, checkout, []string{"branch", "--show-current"}); got != branch {
		t.Errorf("spawn branch = %q, want %q", got, branch)
	}
}

func TestPrepare_DetachesASpawnAtTheWorkItemsBranchWhenItsSpawnersWorktreeIsGone(t *testing.T) {
	t.Parallel()

	// Given the work item's branch behind both the clone's HEAD and the main-line worktree, and no worktree of spawn 3
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	branchHead := gitIn(t, clone, []string{"init", "--quiet"}, append(commitArgs, "init"),
		[]string{"branch", "schematicx/G-6-work"}, []string{"rev-parse", "HEAD"})
	gitIn(t, clone, append(commitArgs, "not on the branch"),
		[]string{"worktree", "add", "--quiet", "--detach", filepath.Join(home, "checkouts", "G-6")})
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: 5 * time.Second}

	// When a reading spawn of that spawn is prepared
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-6", RunID: 9, SpawnRunID: 9, SourceSpawnRunID: 3})
	// Then its checkout is detached at the head of the work item's branch
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	checkout := f.Path("G-6", 9)
	if got := gitIn(t, checkout, []string{"rev-parse", "HEAD"}); got != branchHead {
		t.Errorf("spawn HEAD = %s, want the branch's %s", got, branchHead)
	}
	if got := gitIn(t, checkout, []string{"branch", "--show-current"}); got != "" {
		t.Errorf("spawn branch = %q, want detached", got)
	}
}

func TestPrepare_RefusesASpawnWhenNeitherItsSpawnersWorktreeNorTheWorkItemsBranchIsThere(t *testing.T) {
	t.Parallel()

	// Given a clone with no branch of the work item and no spawner's worktree
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	gitIn(t, clone, []string{"init", "--quiet"}, append(commitArgs, "init"))
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: 5 * time.Second}

	// When a spawn is prepared
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-8", RunID: 4, SpawnRunID: 4})

	// Then it fails saying why, and no checkout is made
	want := "neither the spawner's worktree nor a branch of G-8 is there"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("prepare error = %v, want it to say %q", err, want)
	}
	if _, statErr := os.Stat(f.Path("G-8", 4)); statErr == nil {
		t.Errorf("a checkout is at %s, want none", f.Path("G-8", 4))
	}
}
