package runner_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/runner"
)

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

func TestHandOver_RunsThePrePushHookOnceWithNoInputWhenTheRunRefIsAlreadyAtTheCommit(t *testing.T) {
	t.Parallel()

	// Given the repo's pre-push hook, which writes each run's input down, and the run's commit handed over and left
	// at origin's run ref, as after GitHub refused it
	log := filepath.Join(t.TempDir(), "log")
	s, commit := hookSetup(t, "echo run >> '"+log+"'\ncat >> '"+log+"'")
	req := runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	}
	if handed, err := s.f.HandOver(t.Context(), req); err != nil || handed.Refused {
		t.Fatalf("first hand over = %+v, %v", handed, err)
	}

	// When the same commit is handed over again
	handed, err := s.f.HandOver(t.Context(), req)

	// Then it is taken, and the hook ran once more, with no input, as git push gives it for a ref that is up to date
	if err != nil || handed.Refused {
		t.Fatalf("second hand over = %+v, %v", handed, err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read the hook's log: %v", err)
	}
	want := "run\n" + commit + " " + commit + " refs/runs/7/schematicx/G-5-work " + strings.Repeat("0", len(commit)) +
		"\nrun\n"
	if got := string(data); got != want {
		t.Errorf("hook log = %q, want %q", got, want)
	}
}

func TestHandOver_GivesAFailingHookNoVariableHiddenAfterStart(t *testing.T) {
	// Given a variable in the program's environment that only the Work's CurrentHiddenEnvs names, and the repo's
	// pre-push hook, which prints it and fails
	t.Setenv("LATER_KEY", "later-key-7c2a")
	s, commit := hookSetup(t, "echo \"key=$LATER_KEY\"\nexit 1")
	work := s.work()
	work.CurrentHiddenEnvs = func() []string { return []string{"LATER_KEY"} }

	// When the run's commit is handed over through the runner's Work
	handed, err := work.HandOver(t.Context(), runner.HandOverRequest{
		Repo: "o/r", Ref: "G-5", RunID: 7, Branch: "schematicx/G-5-work", Commit: commit, Authorization: "Bearer k",
	})

	// Then the hook's output, which the agent gets, holds no value of the variable
	if err != nil || !handed.Refused {
		t.Fatalf("hand over = %+v, %v; want refused", handed, err)
	}
	if strings.Contains(handed.Output, "later-key-7c2a") || !strings.Contains(handed.Output, "key=") {
		t.Errorf("hook output = %q, want key= without the value", handed.Output)
	}
}
