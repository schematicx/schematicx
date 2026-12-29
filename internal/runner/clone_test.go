package runner_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	fetch := func(ctx context.Context, clone string, _ time.Duration, refspecs ...string) (string, error) {
		return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
	}
	f := &runner.Folders{
		Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r", URL: origin, Path: old}},
		WorktreeRemoveLimit: 5 * time.Second, Fetch: fetch,
		DefaultBranch: func(context.Context, string) (string, error) { return "main", nil },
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
	s.f.Release(t.Context(), req, false)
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
	s.f.Release(t.Context(), req, false)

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

// hookSetup is an oldSetup whose repo holds .githooks/pre-push with hook, named by the old clone's core.hooksPath,
// and the work item G-5's worktree prepared with one commit beyond main, which it gives.
func hookSetup(t *testing.T, hook string) (oldSetup, string) {
	t.Helper()
	s := newOldSetup(t, map[string]string{".githooks/pre-push": "#!/bin/sh\n" + hook + "\n"})
	gitIn(t, s.old, []string{"config", "core.hooksPath", ".githooks"})
	s.prepare(t, "G-5", 7, "schematicx/G-5-work", false)
	commit := gitIn(t, s.f.Path("G-5", 0), append(commitArgs, "the run's"), []string{"rev-parse", "HEAD"})
	return s, commit
}

func TestHandOver_AnswersAFailingHooksOutputAndHandsNothingOver(t *testing.T) {
	t.Parallel()

	// Given the repo's pre-push hook, which prints blocked and fails
	s, commit := hookSetup(t, "echo blocked\nexit 1")

	// When the run's commit is handed over
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	})
	// Then the answer is refused with the hook's output, and origin has no ref of the run
	if err != nil {
		t.Fatalf("hand over: %v", err)
	}
	if !handed.Refused || !strings.Contains(handed.Output, "blocked") || handed.Ref != "" {
		t.Errorf("handed over = %+v, want refused with blocked", handed)
	}
	if refs := gitIn(t, s.origin, []string{"for-each-ref", "refs/runs/"}); refs != "" {
		t.Errorf("origin's run refs = %q, want none", refs)
	}
}

func TestHandOver_RunsAPassingHookOnceAndPutsTheCommitAtTheRunsRef(t *testing.T) {
	t.Parallel()

	// Given the repo's pre-push hook, which adds a line to a counter file and passes
	counter := filepath.Join(t.TempDir(), "counter")
	s, commit := hookSetup(t, "echo pushed >> '"+counter+"'")

	// When the run's commit is handed over
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	})
	// Then the hook ran once and origin's refs/runs/7/<branch> is the commit
	if err != nil || handed.Refused {
		t.Fatalf("hand over = %+v, %v", handed, err)
	}
	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if got := string(data); got != "pushed\n" {
		t.Errorf("counter = %q, want one line", got)
	}
	ref := "refs/runs/7/schematicx/G-5-work"
	if handed.Ref != ref {
		t.Errorf("ref = %q, want %q", handed.Ref, ref)
	}
	if got := gitIn(t, s.origin, []string{"rev-parse", ref}); got != commit {
		t.Errorf("origin's %s = %s, want %s", ref, got, commit)
	}
}

func TestHandOver_AnswersAFailingHooksWholeOutputAlsoWhenItNamesAGatewayError(t *testing.T) {
	t.Parallel()

	// Given the repo's pre-push hook, which prints an HTTP 503 line and a reason, and fails
	s, commit := hookSetup(t, "echo 'The requested URL returned error: 503'\necho 'dependency check failed'\nexit 1")

	// When the run's commit is handed over
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	})
	// Then the answer is refused with both lines of the hook's output, and origin has no ref of the run
	if err != nil {
		t.Fatalf("hand over: %v", err)
	}
	if !handed.Refused || !strings.Contains(handed.Output, "returned error: 503") ||
		!strings.Contains(handed.Output, "dependency check failed") {
		t.Errorf("handed over = %+v, want refused with the hook's two lines", handed)
	}
	if refs := gitIn(t, s.origin, []string{"for-each-ref", "refs/runs/"}); refs != "" {
		t.Errorf("origin's run refs = %q, want none", refs)
	}
}

func TestHandOver_TellsThePrePushHookTheCommitOriginsRunRefIsAlreadyAt(t *testing.T) {
	t.Parallel()

	// Given the repo's pre-push hook, which writes its input down, and the run's first commit handed over and left at
	// origin's run ref, as after GitHub refused it
	input := filepath.Join(t.TempDir(), "input")
	s, first := hookSetup(t, "cat > '"+input+"'")
	req := runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: first, Authorization: "Bearer k",
	}
	if handed, err := s.f.HandOver(t.Context(), req); err != nil || handed.Refused {
		t.Fatalf("first hand over = %+v, %v", handed, err)
	}
	second := gitIn(t, s.f.Path("G-5", 0), append(commitArgs, "the run's second"), []string{"rev-parse", "HEAD"})

	// When the run's second commit is handed over
	req.Commit = second
	if handed, err := s.f.HandOver(t.Context(), req); err != nil || handed.Refused {
		t.Fatalf("second hand over = %+v, %v", handed, err)
	}

	// Then the hook's input names the first commit as the run ref's present one
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatalf("read the hook's input: %v", err)
	}
	want := second + " " + second + " refs/runs/7/schematicx/G-5-work " + first + "\n"
	if got := string(data); got != want {
		t.Errorf("hook input = %q, want %q", got, want)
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

func TestHandOver_GivesThePrePushHookNeitherAGitHubKeyNorTheRunsKey(t *testing.T) {
	// Given GitHub keys in the program's environment, a run's key, and the repo's pre-push hook, which writes its
	// environment down
	runKey := "Basic run-key-4e8b"
	keys := append(sentinelKeys(t), runKey)
	envFile := filepath.Join(t.TempDir(), "env")
	s, commit := hookSetup(t, "env > '"+envFile+"'")

	// When the run's commit is handed over through the runner's Work with the run's key
	handed, err := s.work().HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: runKey,
	})

	// Then the hook ran and its environment holds none of the keys
	if err != nil || handed.Refused {
		t.Fatalf("hand over = %+v, %v", handed, err)
	}
	assertNoKey(t, envFile, keys)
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

func TestHandOver_WritesTheKeyInNoFileOfTheClonesOrWorktrees(t *testing.T) {
	t.Parallel()

	// Given a run's commit and a key for origin
	s, commit := hookSetup(t, "exit 0")
	key := "Bearer run-key-5f3a9c"

	// When the commit is handed over with the key
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: key,
	})
	// Then no file under the runner's clones or worktrees holds the key
	if err != nil || handed.Refused {
		t.Fatalf("hand over = %+v, %v", handed, err)
	}
	for _, root := range []string{filepath.Join(s.f.Home, "clones"), filepath.Join(s.f.Home, "checkouts")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), "run-key-5f3a9c") {
				t.Errorf("%s holds the key", path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
}

func TestHandOver_HandsOverToTheURLWhenTheClonesOriginNamedAnother(t *testing.T) {
	t.Parallel()

	// Given G-5's worktree with a commit, and then the repo's URL moved to another origin, as the gateway's address
	// changes with each start
	s, commit := hookSetup(t, "true")
	moved := t.TempDir()
	gitIn(t, moved, []string{"clone", "--quiet", "--bare", s.origin, "."})
	s.f.Clones[0].URL = moved

	// When the run's commit is handed over
	handed, err := s.f.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	})

	// Then the new origin has it at the run's ref
	if err != nil || handed.Refused {
		t.Fatalf("hand over = %+v, %v", handed, err)
	}
	if got := gitIn(t, moved, []string{"rev-parse", handed.Ref}); got != commit {
		t.Errorf("the new origin's %s = %s, want %s", handed.Ref, got, commit)
	}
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
	s.f.Release(t.Context(), s.prepare(t, "G-5", 1, branch, false), false)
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

func TestMergeSpawn_FailsNamingWhatToSetWhenGitHasNoNameToCommitWith(t *testing.T) {
	// Given no global or system git settings, an old clone that names nobody to commit as, the work item's worktree
	// and a spawn's branch on origin
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch, _ := s.pushedSpawnBranch(t)

	// When the spawn's branch is merged into the work item's worktree
	_, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})

	// Then it fails saying to set user.name and user.email, globally or in the old clone
	if err == nil || !strings.Contains(err.Error(), "set user.name and user.email with git config --global, or in "+s.old) {
		t.Errorf("merge error = %v, want one saying to set user.name and user.email globally or in %s", err, s.old)
	}
}

func TestMergeSpawn_CommitsAsTheNameAndEmailSetInTheOldCloneAfterAFailedMerge(t *testing.T) {
	// Given no global or system git settings, a merge that failed because the old clone named nobody to commit as,
	// and the person then setting a name and e-mail in the old clone
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := newOldSetup(t, map[string]string{"a.txt": "a\n"})
	gitIn(t, s.old, []string{"config", "--unset", "user.name"}, []string{"config", "--unset", "user.email"})
	s.prepare(t, "G-5", 1, "schematicx/G-5-work", false)
	branch, _ := s.pushedSpawnBranch(t)
	req := runner.MergeRequest{Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn"}
	if _, err := s.f.MergeSpawn(t.Context(), req); err == nil {
		t.Fatal("the first merge succeeded, want it to fail for want of a name")
	}
	gitIn(t, s.old, []string{"config", "user.name", "A Person"}, []string{"config", "user.email", "person@example.com"})

	// When the merge is tried again
	result, err := s.f.MergeSpawn(t.Context(), req)
	// Then the merge commit is the person's
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got := gitIn(t, s.f.Path("G-5", 0), []string{"log", "-1", "--format=%cn <%ce>", result.Commit}); got !=
		"A Person <person@example.com>" {
		t.Errorf("committer = %q, want A Person <person@example.com>", got)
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

func TestMergeSpawn_FailsNamingWhatToSetWhenTheGlobalEmailWasRemovedAfterPrepare(t *testing.T) {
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
	_, err := s.f.MergeSpawn(t.Context(), runner.MergeRequest{
		Repo: "o/r", Ref: "G-5", SpawnRunID: 3, Branch: branch, Number: 12, Title: "Spawn",
	})

	// Then it fails saying to set user.name and user.email, rather than committing with the removed e-mail
	if err == nil || !strings.Contains(err.Error(), "set user.name and user.email with git config --global") {
		t.Errorf("merge error = %v, want one saying to set user.name and user.email", err)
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
