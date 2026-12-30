package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

// mergeSetup makes a clone with the work item ref's worktree on its branch and the spawn spawnRunID's worktree on
// spawnBranch, both starting at a commit with a.txt, and gives the folders and the two worktrees.
func mergeSetup(t *testing.T, ref string, spawnRunID int64, spawnBranch string) (f *runner.Folders, main, spawn string) {
	t.Helper()
	home := t.TempDir()
	clone := runnerClonePath(t, home, "o/r")
	f = &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: 5 * time.Second}
	main, spawn = f.Path(ref, 0), f.Path(ref, spawnRunID)
	gitIn(t, clone, []string{"init", "--quiet"},
		[]string{"config", "user.name", "test"}, []string{"config", "user.email", "test@example.com"})
	writeFile(t, filepath.Join(clone, "a.txt"), "a\n")
	gitIn(t, clone, []string{"add", "a.txt"}, append(commitArgs, "init"),
		[]string{"worktree", "add", "--quiet", "-b", "schematicx/" + ref + "-work", main},
		[]string{"worktree", "add", "--quiet", "-b", spawnBranch, spawn})
	return f, main, spawn
}

func TestMergeSpawn_MergesTheBranchAndAnswersTheShortCommitCarryingTheTrailer(t *testing.T) {
	t.Parallel()

	// Given a spawn whose branch holds a commit the work item's branch lacks
	f, main, spawn := mergeSetup(t, "G-20", 3, "schematicx/G-20-spawn")
	writeFile(t, filepath.Join(spawn, "b.txt"), "b\n")
	gitIn(t, spawn, []string{"add", "b.txt"}, append(commitArgs, "add b"))

	// When merging it
	res, err := f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-20", SpawnRunID: 3, Branch: "schematicx/G-20-spawn", Number: 7, Title: " Add b ",
	})
	// Then the work item's HEAD is a merge commit with the title and trailer, answered by its short name
	if err != nil {
		t.Fatalf("merge spawn: %v", err)
	}
	if res.Conflict != "" || res.NothingNew {
		t.Fatalf("result = %+v, want a merge", res)
	}
	if short := gitIn(t, main, []string{"rev-parse", "--short", "HEAD"}); res.Commit != short {
		t.Errorf("commit = %q, want %q", res.Commit, short)
	}
	if msg := gitIn(t, main, []string{"log", "-1", "--format=%B"}); msg != "Merge #7: Add b\n\nSubtask: #7" {
		t.Errorf("merge message = %q", msg)
	}
	if parents := gitIn(t, main, []string{"log", "-1", "--format=%P"}); len(strings.Fields(parents)) != 2 {
		t.Errorf("parents = %q, want two", parents)
	}
}

func TestMergeSpawn_AnswersNothingNewForABranchHeadAlreadyHolds(t *testing.T) {
	t.Parallel()

	// Given a spawn whose branch has no commit beyond the work item's HEAD
	f, main, _ := mergeSetup(t, "G-21", 4, "schematicx/G-21-spawn")
	before := gitIn(t, main, []string{"rev-parse", "HEAD"})

	// When merging it
	res, err := f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-21", SpawnRunID: 4, Branch: "schematicx/G-21-spawn", Number: 8, Title: "Nothing",
	})
	// Then it answers nothing new and HEAD stays
	if err != nil {
		t.Fatalf("merge spawn: %v", err)
	}
	if !res.NothingNew {
		t.Errorf("result = %+v, want nothing new", res)
	}
	if after := gitIn(t, main, []string{"rev-parse", "HEAD"}); after != before {
		t.Errorf("HEAD = %s, want %s", after, before)
	}
}

func TestMergeSpawn_UndoesAConflictingMergeAndAnswersGitsMessage(t *testing.T) {
	t.Parallel()

	// Given a spawn's branch and the work item's branch that both change a.txt, and an untracked file in the worktree
	f, main, spawn := mergeSetup(t, "G-22", 5, "schematicx/G-22-spawn")
	writeFile(t, filepath.Join(spawn, "a.txt"), "spawn\n")
	gitIn(t, spawn, []string{"commit", "--quiet", "-am", "spawn's a"})
	writeFile(t, filepath.Join(main, "a.txt"), "main\n")
	gitIn(t, main, []string{"commit", "--quiet", "-am", "main's a"})
	writeFile(t, filepath.Join(main, "notes.txt"), "n\n")
	head := gitIn(t, main, []string{"rev-parse", "HEAD"})
	status := gitIn(t, main, []string{"status", "--porcelain"})

	// When merging it
	res, err := f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-22", SpawnRunID: 5, Branch: "schematicx/G-22-spawn", Number: 9, Title: "Clash",
	})
	// Then the merge is undone, HEAD and status as before, and git's conflict message is answered
	if err != nil {
		t.Fatalf("merge spawn: %v", err)
	}
	if !strings.Contains(res.Conflict, "CONFLICT") || strings.Contains(res.Conflict, "status differs") {
		t.Errorf("conflict = %q, want git's conflict message alone", res.Conflict)
	}
	if after := gitIn(t, main, []string{"rev-parse", "HEAD"}); after != head {
		t.Errorf("HEAD = %s, want %s", after, head)
	}
	if after := gitIn(t, main, []string{"status", "--porcelain"}); after != status {
		t.Errorf("status = %q, want %q", after, status)
	}
	if _, err := os.Stat(filepath.Join(gitIn(t, main, []string{"rev-parse", "--absolute-git-dir"}), "MERGE_HEAD")); err == nil {
		t.Error("MERGE_HEAD is still there")
	}
}

func TestMergeSpawn_CommitsTheSpawnsUncommittedWorkWithTheTrailerFirst(t *testing.T) {
	t.Parallel()

	// Given a spawn that left a file uncommitted in its worktree
	f, main, spawn := mergeSetup(t, "G-23", 6, "schematicx/G-23-spawn")
	writeFile(t, filepath.Join(spawn, "left.txt"), "left\n")

	// When merging it
	res, err := f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-23", SpawnRunID: 6, Branch: "schematicx/G-23-spawn", Number: 10, Title: "Leftover",
	})
	// Then the work was committed with the message and trailer, merged, and the spawn's worktree removed
	if err != nil {
		t.Fatalf("merge spawn: %v", err)
	}
	if res.Commit == "" {
		t.Fatalf("result = %+v, want a merge", res)
	}
	msg := gitIn(t, main, []string{"log", "-1", "--format=%B", "schematicx/G-23-spawn"})
	if msg != "Commit the work left uncommitted for #10\n\nSubtask: #10" {
		t.Errorf("spawn commit message = %q", msg)
	}
	if _, err := os.Stat(filepath.Join(main, "left.txt")); err != nil {
		t.Errorf("left.txt not merged: %v", err)
	}
	if f.Exists("G-23", 6) {
		t.Error("the spawn's worktree is still there")
	}
}

func TestMergedSpawnLeft_AnswersWhetherTheSpawnsWorktreeIsLeftWithAllItsWorkMerged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// setUp changes the spawn's committed worktree spawn and the work item's worktree main.
		setUp func(t *testing.T, f *runner.Folders, main, spawn string)
		want  bool
	}{
		{
			name: "merged and clean",
			setUp: func(t *testing.T, _ *runner.Folders, main, _ string) {
				gitIn(t, main, []string{"merge", "--quiet", "--no-ff", "--no-edit", "schematicx/G-40-spawn"})
			},
			want: true,
		},
		{
			name:  "not merged",
			setUp: func(*testing.T, *runner.Folders, string, string) {},
		},
		{
			name: "merged with work left uncommitted",
			setUp: func(t *testing.T, _ *runner.Folders, main, spawn string) {
				gitIn(t, main, []string{"merge", "--quiet", "--no-ff", "--no-edit", "schematicx/G-40-spawn"})
				writeFile(t, filepath.Join(spawn, "c.txt"), "c\n")
			},
		},
		{
			name: "merged and removed",
			setUp: func(t *testing.T, f *runner.Folders, main, _ string) {
				gitIn(t, main, []string{"merge", "--quiet", "--no-ff", "--no-edit", "schematicx/G-40-spawn"})
				if err := f.Remove(t.Context(), "o/r", "G-40", 3); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Given a spawn whose branch holds a commit, changed as the case says
			f, main, spawn := mergeSetup(t, "G-40", 3, "schematicx/G-40-spawn")
			writeFile(t, filepath.Join(spawn, "b.txt"), "b\n")
			gitIn(t, spawn, []string{"add", "b.txt"}, append(commitArgs, "add b"))
			tt.setUp(t, f, main, spawn)

			// When asking whether its worktree is left with all its work merged
			got, err := f.MergedSpawnLeft(t.Context(), runner.MergeRequest{
				Repo: "o/r", Ref: "G-40", SpawnRunID: 3, Branch: "schematicx/G-40-spawn",
			})
			// Then it answers so
			if err != nil {
				t.Fatalf("merged spawn left: %v", err)
			}
			if got != tt.want {
				t.Errorf("merged spawn left = %v, want %v", got, tt.want)
			}
		})
	}
}
