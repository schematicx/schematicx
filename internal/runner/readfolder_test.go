package runner_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// twoServedRepos is Folders serving o/a, whose origin's main holds a.txt, and o/b, whose origin's main holds b.txt,
// fetching from origin and naming main as the default branch, and the head commit of each origin's main by repo.
func twoServedRepos(t *testing.T) (*runner.Folders, map[string]string) {
	t.Helper()
	heads := map[string]string{}
	var clones []runner.Clone
	for repo, file := range map[string]string{"o/a": "a.txt", "o/b": "b.txt"} {
		origin, seed := t.TempDir(), t.TempDir()
		gitIn(t, origin, []string{"init", "--quiet", "--bare", "--initial-branch=main"})
		gitIn(t, seed, []string{"init", "--quiet", "--initial-branch=main"})
		if err := os.WriteFile(filepath.Join(seed, file), []byte(repo), 0o644); err != nil {
			t.Fatal(err)
		}
		heads[repo] = gitIn(t, seed, []string{"add", "-A"}, append(commitArgs, "init"),
			[]string{"push", "--quiet", origin, "main"}, []string{"rev-parse", "HEAD"})
		clones = append(clones, runner.Clone{Repo: repo, URL: origin})
	}
	fetch := func(ctx context.Context, clone, _ string, _ time.Duration, refspecs ...string) (string, error) {
		return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
	}
	defaultBranch := func(context.Context, string, string) (string, error) { return "main", nil }
	return &runner.Folders{
		Home: t.TempDir(), Clones: clones, WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
		DefaultBranch: defaultBranch,
	}, heads
}

func readRequest(runID int64) runner.FolderRequest {
	return runner.FolderRequest{Ref: "G-5", RunID: runID, Repos: []string{"o/a", "o/b"}}
}

func TestPrepare_ChecksEachServedRepoOutDetachedAtOriginsDefaultBranchInTheRunsReadFolder(t *testing.T) {
	t.Parallel()

	// Given Folders serving o/a and o/b
	f, heads := twoServedRepos(t)

	// When run 3 of a work item with no repo prepares its read folder of both
	prepared, err := f.Prepare(t.Context(), readRequest(3))
	// Then each repo is checked out detached at origin's main in its own folder under the run's read folder
	if err != nil || prepared.Failure != nil {
		t.Fatalf("prepare = %+v, %v", prepared, err)
	}
	for repo, file := range map[string]string{"o/a": "a.txt", "o/b": "b.txt"} {
		dir := filepath.Join(f.ReadPath(3), repo)
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Errorf("%s: %v", repo, err)
		}
		if got := gitIn(t, dir, []string{"rev-parse", "HEAD"}); got != heads[repo] {
			t.Errorf("%s HEAD = %s, want origin's main %s", repo, got, heads[repo])
		}
		if out, err := worktree.Git(t.Context(), dir, "symbolic-ref", "-q", "HEAD"); err == nil {
			t.Errorf("%s HEAD is on %s, want it detached", repo, out)
		}
	}
}

func TestPrepare_GivesAReadCheckoutNoRemoteToPushTo(t *testing.T) {
	t.Parallel()

	// Given Folders serving o/a and o/b
	f, _ := twoServedRepos(t)

	// When run 3 of a work item with no repo prepares its read folder of both
	prepared, err := f.Prepare(t.Context(), readRequest(3))
	// Then neither checkout has a remote, so nothing in it reaches the runner's writable clone
	if err != nil || prepared.Failure != nil {
		t.Fatalf("prepare = %+v, %v", prepared, err)
	}
	for _, repo := range []string{"o/a", "o/b"} {
		if remotes := gitIn(t, filepath.Join(f.ReadPath(3), repo), []string{"remote"}); remotes != "" {
			t.Errorf("%s remotes = %q, want none", repo, remotes)
		}
	}
}

func TestRelease_RemovesTheRunsReadFolderAndLeavesAnotherRunsAlone(t *testing.T) {
	t.Parallel()

	// Given runs 3 and 4 of work items with no repo, which prepared their read folders at the same time
	f, _ := twoServedRepos(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, runID := range []int64{3, 4} {
		wg.Go(func() {
			prepared, err := f.Prepare(t.Context(), readRequest(runID))
			if err == nil && prepared.Failure != nil {
				err = errors.New(prepared.Failure.FirstLine)
			}
			errs[i] = err
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	// When run 3's folder is released
	err := f.Release(t.Context(), readRequest(3), false)
	// Then run 3's read folder is gone and run 4's still holds both checkouts
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := os.Stat(f.ReadPath(3)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("run 3's read folder: %v, want it gone", err)
	}
	for _, file := range []string{"o/a/a.txt", "o/b/b.txt"} {
		if _, err := os.Stat(filepath.Join(f.ReadPath(4), file)); err != nil {
			t.Errorf("run 4's %s: %v", file, err)
		}
	}
}

func TestPrepare_LeavesNoReadFolderWhenARepoHasNoClone(t *testing.T) {
	t.Parallel()

	// Given Folders serving o/a and o/b
	f, _ := twoServedRepos(t)

	// When run 3 prepares a read folder of o/a and a repo Folders does not serve
	_, err := f.Prepare(t.Context(), runner.FolderRequest{Ref: "G-5", RunID: 3, Repos: []string{"o/a", "o/missing"}})

	// Then it fails with ErrNoClone and leaves no read folder
	if !errors.Is(err, runner.ErrNoClone) {
		t.Errorf("prepare error = %v, want ErrNoClone", err)
	}
	if _, err := os.Stat(f.ReadPath(3)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("run 3's read folder: %v, want it gone", err)
	}
}

func TestPrepare_StartsASpawnAtTheHeadOfItsSpawnersReadCheckoutOfTheRepoWhenNoSourceWorktreeIsThere(t *testing.T) {
	t.Parallel()

	// Given run 3's read folder of o/a and o/b, and no worktree or branch of G-5
	f, heads := twoServedRepos(t)
	if _, err := f.Prepare(t.Context(), readRequest(3)); err != nil {
		t.Fatalf("prepare the read folder: %v", err)
	}

	// When a writing spawn 4 of run 3 is prepared in o/b
	branch := "schematicx/G-5-spawn-implement-1"
	_, err := f.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/b", Ref: "G-5", RunID: 4, SpawnRunID: 4, SpawnerRunID: 3, Branch: branch,
	})
	// Then its checkout is on its own branch at o/b's head that run 3 read
	if err != nil {
		t.Fatalf("prepare the spawn: %v", err)
	}
	checkout := f.Path("G-5", 4)
	if got := gitIn(t, checkout, []string{"rev-parse", "HEAD"}); got != heads["o/b"] {
		t.Errorf("spawn HEAD = %s, want o/b's %s", got, heads["o/b"])
	}
	if got := gitIn(t, checkout, []string{"branch", "--show-current"}); got != branch {
		t.Errorf("spawn branch = %q, want %q", got, branch)
	}
}
