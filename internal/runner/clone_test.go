package runner_test

import (
	"context"
	"errors"
	"fmt"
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

// runnerClonePath is the folder of the runner's own clone of repo under home, made empty for a test to make the
// clone in.
func runnerClonePath(t *testing.T, home, repo string) string {
	t.Helper()
	dir, ok := (&runner.Folders{Home: home, Clones: []runner.Clone{{Repo: repo}}}).ClonePath(repo)
	if !ok {
		t.Fatalf("no clone path for %s", repo)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// oldSetup is a bare origin, the person's old clone of it and Folders whose only repo o/r has origin as its URL and
// the old clone as its Path, fetching from origin and naming main as its default branch.
type oldSetup struct {
	origin, old string
	f           *runner.Folders
}

// newOldSetup makes an oldSetup whose origin's main holds files, each name with its content, executable when its name
// ends in a hook's name.
func newOldSetup(t *testing.T, files map[string]string) oldSetup {
	t.Helper()
	origin, seed, old := t.TempDir(), t.TempDir(), t.TempDir()
	gitIn(t, origin, []string{"init", "--quiet", "--bare", "--initial-branch=main"})
	gitIn(t, seed, []string{"init", "--quiet", "--initial-branch=main"})
	for name, content := range files {
		path := filepath.Join(seed, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, seed, []string{"add", "-A"}, append(commitArgs, "init"), []string{"push", "--quiet", origin, "main"})
	gitIn(t, old, []string{"clone", "--quiet", origin, "."}, []string{"config", "user.name", "test"},
		[]string{"config", "user.email", "test@example.com"})
	fetch := func(ctx context.Context, clone, _ string, _ time.Duration, refspecs ...string) (string, error) {
		return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
	}
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin, Path: old}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
		DefaultBranch: func(context.Context, string, string) (string, error) { return "main", nil },
	}
	return oldSetup{origin: origin, old: old, f: f}
}

func (s oldSetup) clonePath(t *testing.T) string {
	t.Helper()
	clone, ok := s.f.ClonePath("o/r")
	if !ok {
		t.Fatal("no clone path for o/r")
	}
	return clone
}

// prepare prepares the work item ref's own worktree on branch for run runID and fails the test when it cannot.
func (s oldSetup) prepare(t *testing.T, ref string, runID int64, branch string, branchMade bool) runner.FolderRequest {
	t.Helper()
	req := runner.FolderRequest{Repo: "o/r", Ref: ref, RunID: runID, Branch: branch, BranchMade: branchMade}
	if _, err := s.f.Prepare(t.Context(), req); err != nil {
		t.Fatalf("prepare %s: %v", ref, err)
	}
	return req
}

// state is what git shows of a clone: its refs, its worktrees and its settings.
func state(t *testing.T, clone string) string {
	t.Helper()
	return gitIn(t, clone, []string{"for-each-ref"}) + "\n" +
		gitIn(t, clone, []string{"worktree", "list", "--porcelain"}) + "\n" +
		gitIn(t, clone, []string{"config", "--list"})
}

func TestPrepare_MakesTheRunnersCloneOfTheURLOnFirstUse(t *testing.T) {
	t.Parallel()

	// Given o/r with origin as its URL and no clone of the runner's yet
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	clone := s.clonePath(t)

	// When the work item's first run prepares its worktree on a new branch
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)

	// Then the runner's clone is there with origin as its origin, and holds the worktree
	if got := gitIn(t, clone, []string{"remote", "get-url", "origin"}); got != s.origin {
		t.Errorf("origin = %s, want %s", got, s.origin)
	}
	common := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
	if resolved(t, common) != resolved(t, filepath.Join(clone, ".git")) {
		t.Errorf("worktree's clone = %s, want the runner's %s", common, clone)
	}
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPrepare_MakesTheRunnersCloneAgainAfterItWasDeleted(t *testing.T) {
	t.Parallel()

	// Given a runner's clone that a run made and that was deleted after the run removed its worktree
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	req := s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	if err := s.f.Release(t.Context(), req, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.clonePath(t)); err != nil {
		t.Fatal(err)
	}

	// When another work item's run prepares its worktree
	s.prepare(t, "G-6", 2, "schematicx/G-6-work", false)

	// Then the worktree is checked out at origin's main in a new clone
	want := gitIn(t, s.origin, []string{"rev-parse", "main"})
	if got := gitIn(t, s.f.Path("G-6", 0), []string{"rev-parse", "HEAD"}); got != want {
		t.Errorf("HEAD = %s, want origin's main %s", got, want)
	}
}

// oldWorktree makes the worktree an earlier version kept for the work item G-5 in the old clone, on its branch
// schematicx/G-5-work pushed to origin with one commit beyond main, and gives its folder.
func (s oldSetup) oldWorktree(t *testing.T) string {
	t.Helper()
	const branch = "schematicx/G-5-work"
	dir := filepath.Join(s.f.Home, "worktrees", "G-5")
	gitIn(t, s.old, []string{"worktree", "add", "--quiet", "-b", branch, dir})
	gitIn(t, dir, append(commitArgs, "pushed"), []string{"push", "--quiet", "origin", branch})
	return dir
}

// oldWorkError is the *runner.OldWorkError Prepare of req failed with, failing the test when it did not.
func (s oldSetup) oldWorkError(t *testing.T, req runner.FolderRequest) *runner.OldWorkError {
	t.Helper()
	_, err := s.f.Prepare(t.Context(), req)
	var prepErr *runner.PrepareError
	var oldErr *runner.OldWorkError
	if !errors.As(err, &prepErr) || prepErr.Step != runner.StepOldWork || !errors.As(err, &oldErr) {
		t.Fatalf("prepare error = %v, want an old work error", err)
	}
	return oldErr
}

func TestPrepare_RefusesWhenABranchOfTheOldCloneHasCommitsNotOnGitHub(t *testing.T) {
	t.Parallel()

	// Given a branch of a spawn of the work item that an earlier version made in the old clone, with a commit origin
	// lacks
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	spawnBranch := "schematicx/G-5-spawn-implement-3"
	gitIn(t, s.old, []string{"branch", spawnBranch}, []string{"checkout", "--quiet", spawnBranch},
		append(commitArgs, "only in the old clone"))

	// When the work item's next run prepares its worktree
	oldErr := s.oldWorkError(t, runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: "schematicx/G-5-work"})

	// Then it is refused naming the branch, and no worktree is checked out
	if oldErr.Branch != spawnBranch || oldErr.Folder != s.old {
		t.Errorf("old work = %+v, want branch %s of %s", oldErr, spawnBranch, s.old)
	}
	if s.f.Exists("G-5", 0) {
		t.Error("the run's worktree is there, want none")
	}
}

func TestPrepare_RefusesWhenAnOldWorktreeHasUncommittedChanges(t *testing.T) {
	t.Parallel()

	// Given the worktree an earlier version kept for the work item, its branch on origin and a file not committed
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	dir := s.oldWorktree(t)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// When the work item's next run prepares its worktree on the branch it made
	oldErr := s.oldWorkError(t, runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: branch, BranchMade: true})

	// Then it is refused naming the old worktree
	if oldErr.Folder != dir || oldErr.Branch != "" {
		t.Errorf("old work = %+v, want the worktree %s", oldErr, dir)
	}
}

func TestPrepare_GoesOnFromTheBranchOnGitHubBesideACleanOldWorktree(t *testing.T) {
	t.Parallel()

	// Given the clean worktree an earlier version kept for the work item, its branch's commit on origin, and the old
	// clone's state
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	dir := s.oldWorktree(t)
	before := state(t, s.old)

	// When the work item's next run prepares its worktree on the branch it made
	s.prepare(t, "G-5", 2, branch, true)

	// Then the runner's worktree holds origin's commit, and the old worktree and clone are as they were
	want := gitIn(t, s.origin, []string{"rev-parse", branch})
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != want {
		t.Errorf("HEAD = %s, want origin's %s", got, want)
	}
	if got := gitIn(t, dir, []string{"rev-parse", "HEAD"}); got != want {
		t.Errorf("old worktree's HEAD = %s, want %s", got, want)
	}
	if diff := cmp.Diff(before, state(t, s.old)); diff != "" {
		t.Errorf("old clone (-before +after):\n%s", diff)
	}
}

func TestFindBranch_FindsTheWorkItemsBranchOnOriginByItsRef(t *testing.T) {
	t.Parallel()

	// Given the work item's branch on origin, named from an earlier title, and no runner's clone yet
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"push", "--quiet", "origin", "main:schematicx/G-5-old-title"})

	// When the branch of the work item is looked up
	got, err := s.f.FindBranch(t.Context(), "o/r", "G-5")

	// Then it is origin's branch
	if err != nil || got != "schematicx/G-5-old-title" {
		t.Errorf("branch = %q, %v, want schematicx/G-5-old-title", got, err)
	}
}

func TestHooksLeftBehind_NamesAPrePushHookInTheOldClonesGitFolder(t *testing.T) {
	// Given no global git settings, and an old clone with a pre-push hook in .git/hooks
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	hook := filepath.Join(s.old, ".git", "hooks", "pre-push")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	work := &runner.Work{Home: s.f.Home, Clones: s.f.Clones}

	// When the hooks the runner's clones leave behind are listed
	got := work.HooksLeftBehind(t.Context())

	// Then the hook is named
	if diff := cmp.Diff([]string{resolved(t, hook)}, resolvedAll(t, got)); diff != "" {
		t.Errorf("hooks left behind (-want +got):\n%s", diff)
	}
}

func resolvedAll(t *testing.T, paths []string) []string {
	t.Helper()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, resolved(t, p))
	}
	return out
}

func TestRun_LeavesTheOldCloneAsItWas(t *testing.T) {
	t.Parallel()

	// Given an old clone with a branch of the work item only it has, and its git state
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	gitIn(t, s.old, []string{"branch", branch})
	before := state(t, s.old)

	// When a run prepares its worktree on the branch, commits, hands the commit over and releases the worktree
	req := s.prepare(t, "G-5", 3, branch, true)
	commit := gitIn(t, s.f.Path("G-5", 0), append(commitArgs, "the run's"), []string{"rev-parse", "HEAD"})
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 3, Branch: branch, Commit: commit, Authorization: "Bearer k",
	})
	if err != nil || handed.Refused {
		t.Fatalf("hand over = %+v, %v", handed, err)
	}
	if err := s.f.Release(t.Context(), req, false); err != nil {
		t.Fatal(err)
	}

	// Then the old clone's refs, worktrees and settings are as they were
	if diff := cmp.Diff(before, state(t, s.old)); diff != "" {
		t.Errorf("old clone (-before +after):\n%s", diff)
	}
}

func TestPrepare_CarriesNoHooksPathOutsideTheRepoOverFromTheOldClone(t *testing.T) {
	t.Parallel()

	// Given an old clone whose hooks are a folder outside the repo
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "core.hooksPath", t.TempDir()})

	// When a run makes the runner's clone
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)

	// Then the runner's clone names no hooks folder
	if out, err := worktree.Git(t.Context(), s.clonePath(t), "config", "--local", "--get", "core.hooksPath"); err == nil {
		t.Errorf("core.hooksPath = %q, want none", strings.TrimSpace(out))
	}
}

// work is the runner's Work on s's home and repo, with ALTAIR_TOKEN hidden.
func (s oldSetup) work() *runner.Work {
	return &runner.Work{
		Home: s.f.Home, Clones: s.f.Clones, Fetch: s.f.Fetch, DefaultBranch: s.f.DefaultBranch, HiddenEnvs: []string{"ALTAIR_TOKEN"},
	}
}

// sentinelKeys sets GITHUB_TOKEN and ALTAIR_TOKEN to keys in the program's environment, and gives them.
func sentinelKeys(t *testing.T) []string {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "main-key-5d1e")
	t.Setenv("ALTAIR_TOKEN", "altair-key-93b0")
	return []string{"main-key-5d1e", "altair-key-93b0"}
}

// assertNoKey fails the test when the file at path is missing or holds one of keys.
func assertNoKey(t *testing.T, path string, keys []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the hook's environment: %v", err)
	}
	for _, key := range keys {
		if strings.Contains(string(data), key) {
			t.Errorf("the hook's environment holds %q", key)
		}
	}
}

func TestPrepare_GivesTheReposHooksNoGitHubKeyFromTheProgramsEnvironment(t *testing.T) {
	// Given GitHub keys in the program's environment and the repo's post-checkout hook, which writes its environment
	// down
	keys := sentinelKeys(t)
	envFile := filepath.Join(t.TempDir(), "env")
	s := newOldSetup(t, map[string]string{".githooks/post-checkout": "#!/bin/sh\nenv > '" + envFile + "'\n"})
	gitIn(t, s.old, []string{"config", "core.hooksPath", ".githooks"})

	// When a run prepares its worktree through the runner's Work
	prepared, err := s.work().Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work",
	})

	// Then the hook ran and its environment holds neither key
	if err != nil || prepared.Failure != nil {
		t.Fatalf("prepare = %+v, %v", prepared, err)
	}
	assertNoKey(t, envFile, keys)
}

func TestPrepare_GivesTheReposHooksNoVariableHiddenAfterStart(t *testing.T) {
	// Given a variable in the program's environment that only the Work's CurrentHiddenEnvs names, and the repo's
	// post-checkout hook, which writes its environment down
	t.Setenv("LATER_KEY", "later-key-7c2a")
	envFile := filepath.Join(t.TempDir(), "env")
	s := newOldSetup(t, map[string]string{".githooks/post-checkout": "#!/bin/sh\nenv > '" + envFile + "'\n"})
	gitIn(t, s.old, []string{"config", "core.hooksPath", ".githooks"})
	work := s.work()
	work.CurrentHiddenEnvs = func() []string { return []string{"LATER_KEY"} }

	// When a run prepares its worktree through the runner's Work
	prepared, err := work.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work",
	})

	// Then the hook ran and its environment holds no value of the variable
	if err != nil || prepared.Failure != nil {
		t.Fatalf("prepare = %+v, %v", prepared, err)
	}
	assertNoKey(t, envFile, []string{"later-key-7c2a"})
}

func TestPrepare_FetchesFromTheURLWhenTheClonesOriginNamedAnother(t *testing.T) {
	t.Parallel()

	// Given the runner's clone of o/r, and then the repo's URL moved to another origin whose main is a commit ahead
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	moved, seed := t.TempDir(), t.TempDir()
	gitIn(t, moved, []string{"clone", "--quiet", "--bare", s.origin, "."})
	gitIn(t, seed, []string{"clone", "--quiet", moved, "."})
	ahead := gitIn(t, seed, append(commitArgs, "ahead"), []string{"push", "--quiet", "origin", "main"},
		[]string{"rev-parse", "HEAD"})
	s.f.Clones[0].URL = moved

	// When a run of another work item prepares a new branch
	s.prepare(t, "G-6", 2, "schematicx/G-6-work", false)

	// Then the branch starts at the new origin's main
	if got := gitIn(t, s.f.Path("G-6", 0), []string{"rev-parse", "HEAD"}); got != ahead {
		t.Errorf("G-6's HEAD = %s, want the new origin's main %s", got, ahead)
	}
}

func TestPushed_CountsTheCommitsUpToThePushedOneAsPushed(t *testing.T) {
	t.Parallel()

	// Given G-5's worktree with a commit beyond main that origin's branch does not have
	s, commit := hookSetup(t, "true")
	req := runner.PushRequest{Repo: "o/r", Ref: "G-5", Branch: "schematicx/G-5-work", Base: "main"}

	// When the push of the commit is recorded
	if err := s.f.Pushed(t.Context(), req, commit); err != nil {
		t.Fatalf("Pushed: %v", err)
	}

	// Then no commit of the branch counts as unpushed
	facts, err := s.f.PushFacts(t.Context(), req)
	if err != nil || facts.UnpushedError != "" || facts.Unpushed != 0 {
		t.Errorf("push facts = %+v, %v, want nothing unpushed", facts, err)
	}
}

// recordGitEnv puts a git first on PATH that appends its environment to the file it gives, then runs the real git.
func recordGitEnv(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env")
	script := "#!/bin/sh\nenv >> '" + envFile + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return envFile
}

func TestPushFacts_GivesGitNoGitHubKeyFromTheProgramsEnvironment(t *testing.T) {
	// Given GitHub keys in the program's environment, a prepared worktree, and a git that writes its environment down
	keys := sentinelKeys(t)
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	work := s.work()
	if prepared, err := work.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work",
	}); err != nil || prepared.Failure != nil {
		t.Fatalf("prepare = %+v, %v", prepared, err)
	}
	envFile := recordGitEnv(t)

	// When the worktree's push facts are read through the runner's Work
	facts, err := work.PushFacts(t.Context(), runner.PushRequest{
		Repo: "o/r", Ref: "G-5", Branch: "schematicx/G-5-work", Base: "main",
	})

	// Then the commits were counted and no git got either key
	if err != nil || facts.AheadOfBaseError != "" {
		t.Fatalf("push facts = %+v, %v", facts, err)
	}
	assertNoKey(t, envFile, keys)
}

func TestHooksLeftBehind_GivesGitNoGitHubKeyFromTheProgramsEnvironment(t *testing.T) {
	// Given GitHub keys in the program's environment, an old clone, and a git that writes its environment down
	keys := sentinelKeys(t)
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	envFile := recordGitEnv(t)

	// When the hooks the runner's clones leave behind are listed through the runner's Work
	s.work().HooksLeftBehind(t.Context())

	// Then no git got either key
	assertNoKey(t, envFile, keys)
}

func TestFindBranch_FindsABranchPushedToOriginSinceTheClonesLastFetch(t *testing.T) {
	t.Parallel()

	// Given the runner's clone, made before the work item's branch, named from an earlier title, was pushed to origin
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	s.prepare(t, "G-6", 1, "schematicx/G-6-other", false)
	gitIn(t, s.old, []string{"push", "--quiet", "origin", "main:schematicx/G-5-old-title"})

	// When the branch of the work item is looked up
	got, err := s.f.FindBranch(t.Context(), "o/r", "G-5")

	// Then it is origin's branch
	if err != nil || got != "schematicx/G-5-old-title" {
		t.Errorf("branch = %q, %v, want schematicx/G-5-old-title", got, err)
	}
}

// pushedSpawnBranch pushes a spawn branch of G-5 with a commit of its own to origin from the old clone, and gives the
// branch and its commit.
func (s oldSetup) pushedSpawnBranch(t *testing.T) (string, string) {
	t.Helper()
	branch := "schematicx/G-5-spawn-implement-3"
	gitIn(t, s.old, []string{"checkout", "--quiet", "-b", branch})
	writeFile(t, filepath.Join(s.old, "spawn.txt"), "spawn\n")
	gitIn(t, s.old, []string{"add", "spawn.txt"}, append(commitArgs, "spawn's work"),
		[]string{"push", "--quiet", "origin", branch}, []string{"checkout", "--quiet", "main"})
	return branch, gitIn(t, s.old, []string{"rev-parse", branch})
}

func TestMergeSpawn_MergesASpawnBranchThatIsOnlyOnOrigin(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree, and a spawn's branch pushed to origin by hand with no checkout of it
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch, _ := s.pushedSpawnBranch(t)

	// When the spawn's branch is merged into the work item's worktree
	got, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})

	// Then it is merged with the spawn's file
	if err != nil || got.Commit == "" {
		t.Fatalf("merge = %+v, %v, want a merge commit", got, err)
	}
	if _, err := os.Stat(filepath.Join(s.f.Path("G-5", 0), "spawn.txt")); err != nil {
		t.Errorf("spawn.txt after the merge: %v", err)
	}
}

func TestPrepare_ChecksOutASpawnBranchThatIsOnlyOnOriginAtItsPushedCommit(t *testing.T) {
	t.Parallel()

	// Given a spawn's branch pushed to origin by hand before the runner's clone was made
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch, pushed := s.pushedSpawnBranch(t)
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)

	// When the spawn's checkout is prepared on its branch
	if _, err := s.f.Prepare(t.Context(), runner.FolderRequest{
		Repo: "o/r", Ref: "G-5", RunID: 3, SpawnRunID: 3, Branch: branch,
	}); err != nil {
		t.Fatalf("prepare the spawn: %v", err)
	}

	// Then it is at the pushed commit
	if got := gitIn(t, s.f.Path("G-5", 3), []string{"rev-parse", "HEAD"}); got != pushed {
		t.Errorf("spawn's HEAD = %s, want the pushed %s", got, pushed)
	}
}

func TestPrepare_RefusesWhenAnOldWorktreeHasAnUntrackedFileItsSettingsHide(t *testing.T) {
	t.Parallel()

	// Given the worktree an earlier version kept for the work item, an untracked file in it, and the old clone set to
	// show no untracked files
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	dir := s.oldWorktree(t)
	gitIn(t, s.old, []string{"config", "status.showUntrackedFiles", "no"})
	writeFile(t, filepath.Join(dir, "notes.txt"), "not committed\n")

	// When the work item's next run prepares its worktree on the branch it made
	oldErr := s.oldWorkError(t, runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: branch, BranchMade: true})

	// Then it is refused naming the old worktree
	if oldErr.Folder != dir || oldErr.Branch != "" || oldErr.Unreadable != "" {
		t.Errorf("old work = %+v, want the worktree %s with changes", oldErr, dir)
	}
}

func TestPrepare_RefusesWhenAnOldWorktreeCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given the worktree an earlier version kept for the work item, whose link to the old clone is broken
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	dir := s.oldWorktree(t)
	writeFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(t.TempDir(), "moved")+"\n")

	// When the work item's next run prepares its worktree on the branch it made
	oldErr := s.oldWorkError(t, runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: branch, BranchMade: true})

	// Then it is refused naming the old worktree as unreadable
	if oldErr.Folder != dir || oldErr.Unreadable == "" {
		t.Errorf("old work = %+v, want the worktree %s as unreadable", oldErr, dir)
	}
}

func TestPrepare_RefusesWhenTheOldClonesBranchesCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given an old clone that git cannot read
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	writeFile(t, filepath.Join(s.old, ".git", "HEAD"), "not a ref\n")

	// When the work item's first run prepares its worktree
	oldErr := s.oldWorkError(t, runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work"})

	// Then it is refused naming the old clone as unreadable
	if oldErr.Folder != s.old || oldErr.Unreadable == "" {
		t.Errorf("old work = %+v, want the old clone %s as unreadable", oldErr, s.old)
	}
}

func TestPrepare_IgnoresTheOldClonesBranchOnceTheRunnersCloneHasTheWorkItemsBranch(t *testing.T) {
	t.Parallel()

	// Given a run that prepared the work item's branch in the runner's clone and ended, then a local commit on that branch in the
	// old clone that origin lacks
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	branch := "schematicx/G-5-work"
	if err := s.f.Release(t.Context(), s.prepare(t, "G-5", 1, branch, false), false); err != nil {
		t.Fatal(err)
	}
	gitIn(t, s.old, []string{"checkout", "--quiet", "-b", branch}, append(commitArgs, "the person's own"))

	// When the work item's next run prepares its worktree on the branch it made
	_, err := s.f.Prepare(t.Context(), runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: branch, BranchMade: true})
	// Then it goes on
	if err != nil {
		t.Errorf("prepare: %v, want it to go on", err)
	}
}

func TestHooksLeftBehind_NamesAPrePushHookInAnUntrackedHooksPathInsideTheRepo(t *testing.T) {
	// Given no global git settings, and an old clone whose core.hooksPath names a folder inside the repo that git does
	// not track, holding a pre-push hook
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "core.hooksPath", ".husky/_"})
	hook := filepath.Join(s.old, ".husky", "_", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	work := &runner.Work{Home: s.f.Home, Clones: s.f.Clones}

	// When the hooks the runner's clones leave behind are listed
	got := work.HooksLeftBehind(t.Context())

	// Then the hook is named
	if diff := cmp.Diff([]string{resolved(t, hook)}, resolvedAll(t, got)); diff != "" {
		t.Errorf("hooks left behind (-want +got):\n%s", diff)
	}
}

func TestPrepare_ChecksOutTheRenamedBranchOnGitHubAndNotTheOneDeletedThere(t *testing.T) {
	t.Parallel()

	// Given the runner's clone, made by another work item while G-5's branch was schematicx/G-5-alpha, and that branch
	// renamed on origin since to schematicx/G-5-beta with a new commit on top
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"push", "--quiet", "origin", "main:schematicx/G-5-alpha"})
	s.prepare(t, "G-6", 1, "schematicx/G-6-other", false)
	writeFile(t, filepath.Join(s.old, "b.txt"), "b\n")
	gitIn(t, s.old, []string{"add", "b.txt"}, append(commitArgs, "beta's work"),
		[]string{"push", "--quiet", "origin", "HEAD:schematicx/G-5-beta", ":schematicx/G-5-alpha"})
	want := gitIn(t, s.old, []string{"rev-parse", "HEAD"})

	// When G-5's branch is looked up and its worktree is prepared on it
	branch, err := s.f.FindBranch(t.Context(), "o/r", "G-5")
	if err != nil {
		t.Fatalf("find the branch: %v", err)
	}
	s.prepare(t, "G-5", 2, branch, true)

	// Then the worktree is on schematicx/G-5-beta at its new commit
	if branch != "schematicx/G-5-beta" {
		t.Errorf("branch = %q, want schematicx/G-5-beta", branch)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"rev-parse", "HEAD"}); got != want {
		t.Errorf("HEAD = %s, want %s", got, want)
	}
}

func TestPrepare_CommitsWithTheNameAndEmailSetOnlyInTheOldClone(t *testing.T) {
	t.Parallel()

	// Given an old clone whose own settings name who commits
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "user.name", "A Person"}, []string{"config", "user.email", "person@example.com"})

	// When the work item's first run prepares its worktree, and a commit is made there
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	gitIn(t, s.f.Path("G-5", 0), []string{"commit", "--quiet", "--allow-empty", "-m", "work"})

	// Then the commit is the person's
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"log", "-1", "--format=%an <%ae> %cn <%ce>"}); got !=
		"A Person <person@example.com> A Person <person@example.com>" {
		t.Errorf("author and committer = %q, want A Person <person@example.com> for both", got)
	}
}

// uncommittedSpawn prepares a spawn of G-5 with a file left uncommitted in its worktree, and gives its branch.
func (s oldSetup) uncommittedSpawn(t *testing.T) string {
	t.Helper()
	const branch = "schematicx/G-5-spawn-implement-3"
	req := runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 3, SpawnRunID: 3, Branch: branch}
	if _, err := s.f.Prepare(t.Context(), req); err != nil {
		t.Fatalf("prepare the spawn: %v", err)
	}
	writeFile(t, filepath.Join(s.f.Path("G-5", 3), "spawn.txt"), "spawn\n")
	return branch
}

// gitSettings is every git setting the clone reads, where from, and the bytes of the clone's and the global config.
func (s oldSetup) gitSettings(t *testing.T, global string) string {
	t.Helper()
	clone := s.clonePath(t)
	own, err := os.ReadFile(filepath.Join(clone, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	globalContent, err := os.ReadFile(global)
	if err != nil {
		t.Fatal(err)
	}
	return gitIn(t, clone, []string{"config", "--list", "--show-origin"}) + "\n" + string(own) + "\n" +
		string(globalContent)
}

// mergeIdentities are the author and committer of the merge commit of result and of the spawn commit it merged.
func mergeIdentities(t *testing.T, dir string, result runner.MergeResult) []string {
	t.Helper()
	var got []string
	for _, commit := range []string{result.Commit, result.Commit + "^2"} {
		got = append(got, gitIn(t, dir, []string{"log", "-1", "--format=%an <%ae> %cn <%ce>", commit}))
	}
	return got
}

func TestMergeSpawn_CommitsAsTheIdentityGitNamesElseAsSchematicx(t *testing.T) {
	tests := []struct {
		name   string
		global string
		// oldName and oldEmail are set in the old clone, unless empty.
		oldName, oldEmail string
		want              string
	}{
		{
			name: "no identity anywhere",
			want: "Schematicx <schematicx@example.com> Schematicx <schematicx@example.com>",
		},
		{
			name:   "only a global identity",
			global: "[user]\n\tname = Global Person\n\temail = global@example.com\n",
			want:   "Global Person <global@example.com> Global Person <global@example.com>",
		},
		{
			name:    "only the old clone's identity",
			oldName: "A Person", oldEmail: "person@example.com",
			want: "A Person <person@example.com> A Person <person@example.com>",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given no system git settings, the global settings of the case, an old clone with the case's identity, the
			// work item's worktree, and a spawn that left its work uncommitted
			global := filepath.Join(t.TempDir(), "global.gitconfig")
			if err := os.WriteFile(global, []byte(tt.global), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
			gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
			if tt.oldName != "" {
				gitIn(t, s.old, []string{"config", "user.name", tt.oldName}, []string{"config", "user.email", tt.oldEmail})
			}
			s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
			branch := s.uncommittedSpawn(t)
			req := runner.MergeRequest{Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn"}
			before := s.gitSettings(t, global)

			// When the spawn is merged into the work item's worktree
			result, err := s.f.MergeSpawn(t.Context(), req)
			// Then the spawn's work and the merge are both committed by the identity git names, else by Schematicx,
			// and no git setting changed
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			got := mergeIdentities(t, s.f.Path("G-5", 0), result)
			if diff := cmp.Diff([]string{tt.want, tt.want}, got); diff != "" {
				t.Errorf("author and committer of the merge and the spawn's commit (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(before, s.gitSettings(t, global)); diff != "" {
				t.Errorf("git settings changed (-before +after):\n%s", diff)
			}
		})
	}
}

func TestMergeSpawn_CommitsInEachWorktreeAsTheIdentityAnIncludeIfGivesItsBranch(t *testing.T) {
	// Given global settings that name someone only on the spawn's branch, an old clone that names nobody, the work
	// item's worktree, and a spawn that left its work uncommitted
	dir := t.TempDir()
	global := filepath.Join(dir, "global.gitconfig")
	writeFile(t, filepath.Join(dir, "spawn.gitconfig"), "[user]\n\tname = Spawn Person\n\temail = spawn@example.com\n")
	writeFile(t, global, "[includeIf \"onbranch:schematicx/G-5-spawn-implement-3\"]\n\tpath = spawn.gitconfig\n")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch := s.uncommittedSpawn(t)

	// When the spawn is merged into the work item's worktree
	result, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})
	// Then the merge is by Schematicx and the spawn's commit by the person its branch's settings name
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	want := []string{
		"Schematicx <schematicx@example.com> Schematicx <schematicx@example.com>",
		"Spawn Person <spawn@example.com> Spawn Person <spawn@example.com>",
	}
	if diff := cmp.Diff(want, mergeIdentities(t, s.f.Path("G-5", 0), result)); diff != "" {
		t.Errorf("author and committer of the merge and the spawn's commit (-want +got):\n%s", diff)
	}
}

func TestPrepare_CommitsWithTheNameAndEmailAGlobalIncludeIfGivesTheOldClone(t *testing.T) {
	// Given global settings with a default e-mail and an includeIf that gives the old clone's folder another, and an
	// old clone that names nobody itself
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
	settings := t.TempDir()
	work := filepath.Join(settings, "work.gitconfig")
	if err := os.WriteFile(work, []byte("[user]\n\tname = Work Person\n\temail = work@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(settings, "global.gitconfig")
	content := fmt.Sprintf("[user]\n\tname = Home Person\n\temail = home@example.com\n"+
		"[includeIf \"gitdir:%s/\"]\n\tpath = %s\n", filepath.ToSlash(s.old), filepath.ToSlash(work))
	if err := os.WriteFile(global, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	// When the work item's first run prepares its worktree, and a commit is made there
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	gitIn(t, s.f.Path("G-5", 0), []string{"commit", "--quiet", "--allow-empty", "-m", "work"})

	// Then the commit has the e-mail the includeIf gives
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"log", "-1", "--format=%an <%ae>"}); got !=
		"Work Person <work@example.com>" {
		t.Errorf("author = %q, want Work Person <work@example.com>", got)
	}
}

func TestMergeSpawn_CommitsWithSchematicxsEmailWhenTheGlobalEmailWasRemovedAfterPrepare(t *testing.T) {
	// Given a global name and e-mail, an old clone that names nobody itself, the work item's worktree prepared with
	// them and a spawn's branch on origin, and then the global e-mail removed
	global := filepath.Join(t.TempDir(), "global.gitconfig")
	if err := os.WriteFile(global, []byte("[user]\n\tname = A Person\n\temail = old@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch, _ := s.pushedSpawnBranch(t)
	if err := os.WriteFile(global, []byte("[user]\n\tname = A Person\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// When the spawn's branch is merged into the work item's worktree
	result, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})
	// Then the merge is committed with the global name and Schematicx's e-mail, rather than the removed one
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"log", "-1", "--format=%cn <%ce>", result.Commit}); got !=
		"A Person <schematicx@example.com>" {
		t.Errorf("committer = %q, want A Person <schematicx@example.com>", got)
	}
}

func TestMergeSpawn_MergesASpawnBranchTheClonesOriginRefsAlreadyHold(t *testing.T) {
	t.Parallel()

	// Given the work item's worktree, and a spawn's branch pushed to origin by hand that the runner's clone has fetched
	// with no local branch of it
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch, _ := s.pushedSpawnBranch(t)
	gitIn(t, s.clonePath(t), []string{"fetch", "--quiet", "origin"})

	// When the spawn's branch is merged into the work item's worktree
	got, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})

	// Then it is merged with the spawn's file
	if err != nil || got.Commit == "" {
		t.Fatalf("merge = %+v, %v, want a merge commit", got, err)
	}
	if _, err := os.Stat(filepath.Join(s.f.Path("G-5", 0), "spawn.txt")); err != nil {
		t.Errorf("spawn.txt after the merge: %v", err)
	}
}

func TestPrepare_TakesARepoOutsideTheClonesFromOriginUsingTheCloneInTheFolderWithOriginItsOrigin(t *testing.T) {
	t.Parallel()

	// Given Folders with no configured repo and an Origin, and a clone of acme/widgets already in its folder
	origin := originWithMain(t)
	home := t.TempDir()
	clone := runnerClonePath(t, home, "acme/widgets")
	gitIn(t, clone, []string{"clone", "--quiet", origin, "."}, []string{"config", "user.name", "test"},
		[]string{"config", "user.email", "test@example.com"})
	f := &runner.Folders{
		Home: home, Origin: "http://127.0.0.1:41234", WorktreeRemoveLimit: 5 * time.Second,
		Fetch:         func(context.Context, string, string, time.Duration, ...string) (string, error) { return "", nil },
		DefaultBranch: func(context.Context, string, string) (string, error) { return "main", nil },
	}

	// When a run of acme/widgets prepares its worktree on a new branch
	req := runner.FolderRequest{Repo: "acme/widgets", Ref: "G-5", RunID: 1, Branch: "schematicx/G-5-work"}
	if _, err := f.Prepare(t.Context(), req); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	// Then the worktree is of the clone in the folder, whose origin is Origin's address of the repo
	want := "http://127.0.0.1:41234/git/acme/widgets.git"
	if got := gitIn(t, f.Path("G-5", 0), []string{"config", "--get", "remote.origin.url"}); got != want {
		t.Errorf("worktree's remote.origin.url = %s, want %s", got, want)
	}
	common := gitIn(t, f.Path("G-5", 0), []string{"rev-parse", "--path-format=absolute", "--git-common-dir"})
	if resolved(t, common) != resolved(t, filepath.Join(clone, ".git")) {
		t.Errorf("worktree's clone = %s, want the one in the folder, %s", common, clone)
	}
}

func TestDo_AnswersCloneBusyWhenTheOldWorkFetchFindsTheCloneHeldAndPreparesOnceItIsFree(t *testing.T) {
	t.Parallel()

	// Given the runner's clone, a spawn branch of the work item in the old clone pushed to origin after that clone's
	// last fetch, and another git call holding the runner's clone
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	s.prepare(t, "G-6", 1, "schematicx/G-6-work", false)
	spawnBranch := "schematicx/G-5-spawn-implement-3"
	gitIn(t, s.old, []string{"branch", spawnBranch}, []string{"checkout", "--quiet", spawnBranch},
		append(commitArgs, "pushed later"), []string{"push", "--quiet", "origin", spawnBranch})
	unlock, err := worktree.LockClone(t.Context(), s.clonePath(t))
	if err != nil {
		t.Fatal(err)
	}
	work := s.work()
	req := runner.ActionRequest{
		Kind: runner.ActionPrepare, NoCloneWait: true,
		Folder: runner.FolderRequest{Repo: "o/r", Ref: "G-5", RunID: 2, Branch: "schematicx/G-5-work"},
	}

	// When the work item's run prepares its worktree without waiting for the clone, and again once the clone is free
	busy := work.Do(t.Context(), req)
	unlock()
	again := work.Do(t.Context(), req)

	// Then the first answers that the clone was busy at the old work check, and the second prepares the worktree
	if f := busy.Prepared.Failure; f == nil || f.Step != runner.StepOldWork || !f.CloneBusy || !busy.CloneBusy {
		t.Errorf("first answer = %+v, failure %+v, want clone busy at %s", busy, f, runner.StepOldWork)
	}
	if again.Failure != "" || again.Prepared.Failure != nil {
		t.Errorf("second answer = %+v, failure %+v, want the worktree prepared", again, again.Prepared.Failure)
	}
}
