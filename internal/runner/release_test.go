package runner_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

func TestReleaseTmp_ReturnsTheRemovalThatFailed(t *testing.T) {
	t.Parallel()

	// Given run 4's temporary folder, whose removal the filesystem refuses
	home := newTmpHome(t)
	mustWrite(t, filepath.Join(home, "tmp", "4", "file"), "x")
	refused := errors.New("device busy")
	f := &runner.Folders{Home: home, RemoveTree: func(string, string) error { return refused }}

	// When the run's temporary folder is released
	err := f.ReleaseTmp("G-1", 4)

	// Then the refusal is returned
	if !errors.Is(err, refused) {
		t.Errorf("release tmp = %v, want %v", err, refused)
	}
}

func TestReleaseTmp_ReturnsNilOnceTheFolderIsGone(t *testing.T) {
	t.Parallel()

	// Given run 4's temporary folder
	home := newTmpHome(t)
	dir := filepath.Join(home, "tmp", "4")
	mustWrite(t, filepath.Join(dir, "file"), "x")
	f := &runner.Folders{Home: home}

	// When the run's temporary folder is released
	err := f.ReleaseTmp("G-1", 4)
	// Then it returns nil and the folder is gone
	if err != nil {
		t.Errorf("release tmp = %v, want nil", err)
	}
	assertGone(t, dir)
}

func TestRelease_ReturnsErrNoCloneForARepoWithoutOne(t *testing.T) {
	t.Parallel()

	// Given folders with no clone of o/other
	f := &runner.Folders{Home: t.TempDir(), Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: time.Minute}

	// When a run of o/other releases its worktree
	err := f.Release(t.Context(), runner.FolderRequest{Repo: "o/other", Ref: "G-1", RunID: 1}, false)

	// Then it returns ErrNoClone
	if !errors.Is(err, runner.ErrNoClone) {
		t.Errorf("release = %v, want ErrNoClone", err)
	}
}

func TestRemove_ReturnsTheFailedRemovalOfAFolderGitCannotRemove(t *testing.T) {
	t.Parallel()

	// Given a folder at G-1's worktree path in a home whose clone of o/r is no git repository
	home := t.TempDir()
	mustWrite(t, filepath.Join(home, "checkouts", "G-1", "file"), "x")
	mustWrite(t, filepath.Join(runnerClonePath(t, home, "o/r"), "file"), "x")
	f := &runner.Folders{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}, WorktreeRemoveLimit: time.Minute}

	// When G-1's worktree is removed
	err := f.Remove(t.Context(), "o/r", "G-1", 0)

	// Then the failure is returned
	if err == nil {
		t.Error("remove = nil, want the failed removal")
	}
}

func TestWorkDo_AnswersAFailedReleaseTmpAsItsFailure(t *testing.T) {
	t.Parallel()

	// Given a work whose removal of run 4's temporary folder the filesystem refuses
	home := newTmpHome(t)
	mustWrite(t, filepath.Join(home, "tmp", "4", "file"), "x")
	w := &runner.Work{Home: home, RemoveTree: func(string, string) error { return errors.New("device busy") }}

	// When a release_tmp action of run 4 is carried out
	answer := w.Do(t.Context(), runner.ActionRequest{Kind: runner.ActionReleaseTmp, Ref: "G-1", RunID: 4})

	// Then the answer's failure names the refusal
	if !strings.Contains(answer.Failure, "device busy") {
		t.Errorf("failure = %q, want it to name the refusal", answer.Failure)
	}
}

func TestWorkDo_AnswersAFailedRemoveLeftoversAsItsFailure(t *testing.T) {
	t.Parallel()

	// Given a work whose removal of run 4's leftover temporary folder the filesystem refuses
	home := newTmpHome(t)
	mustWrite(t, filepath.Join(home, "tmp", "4", "file"), "x")
	w := &runner.Work{Home: home, RemoveTree: func(string, string) error { return errors.New("device busy") }}

	// When a remove_leftovers action is carried out
	answer := w.Do(t.Context(), runner.ActionRequest{Kind: runner.ActionRemoveLeftovers})

	// Then the answer's failure names the refusal
	if !strings.Contains(answer.Failure, "device busy") {
		t.Errorf("failure = %q, want it to name the refusal", answer.Failure)
	}
}

func TestWorkDo_AnswersAFailedPruneAsItsFailure(t *testing.T) {
	t.Parallel()

	// Given a clone of o/r whose .git folder git cannot read as a repository
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(runnerClonePath(t, home, "o/r"), ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := &runner.Work{Home: home, Clones: []runner.Clone{{Repo: "o/r"}}}

	// When a prune action is carried out
	answer := w.Do(t.Context(), runner.ActionRequest{Kind: runner.ActionPrune})

	// Then the answer has a failure
	if answer.Failure == "" {
		t.Error("failure = \"\", want the failed prune")
	}
}

func TestWorkDo_AnswersAFailedBranchReadOfTheWorktreeAsItsFailure(t *testing.T) {
	t.Parallel()

	// Given a folder at G-1's worktree path that git cannot read as a worktree
	home := t.TempDir()
	mustWrite(t, filepath.Join(home, "checkouts", "G-1", ".git"), "gitdir: nowhere\n")
	w := &runner.Work{Home: home}

	// When the worktree is read for a branch with G-1's prefix
	answer := w.Do(t.Context(), runner.ActionRequest{
		Kind: runner.ActionOnBranchWithPrefix, Ref: "G-1", Prefix: "schematicx/G-1-",
	})

	// Then the answer has a failure
	if answer.Failure == "" {
		t.Errorf("answer = %+v, want a failure", answer)
	}
}
