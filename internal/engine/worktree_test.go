package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

func TestRunOnce_StopsAHangingPostCheckoutHookAndItsChildrenAtTheTimeLimit(t *testing.T) {
	t.Parallel()

	// Given a station with a time limit of 2s, a post-checkout hook that starts a child sleep and then sleeps
	// itself, and a claude that counts its calls
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Second
	pidFile := filepath.Join(t.TempDir(), "child")
	hook := "#!/bin/sh\nsleep 30 & echo $! > '" + pidFile + "'\nsleep 30\n"
	hooks := filepath.Join(f.clone, ".git", "hooks")
	fakeclaude.WriteExecutable(t, filepath.Join(hooks, "post-checkout"), hook)
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")

	// When the engine runs once
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s after a time limit of 2s")
	}

	// Then the run is failed at the time limit, claude never ran and the hook's child sleep is gone
	d := detail(t, f.store)
	want := "stopped at the time limit of 2s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the hook did not start its child: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, strings.TrimSpace(string(pid))) {
		if time.Now().After(deadline) {
			t.Fatalf("hook's child sleep %s is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunOnce_EndsTheRunDoneWhenRemovingTheWorktreeHangsPastItsLimit(t *testing.T) {
	// Given a worktree remove limit of 500ms, a git that hangs on worktree remove and a claude that succeeds
	f := newFixture(t, "")
	workOf(t, f.engine).WorktreeRemoveLimit = 500 * time.Millisecond
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	wrapper := "#!/bin/sh\nif [ \"$3\" = worktree ] && [ \"$4\" = remove ]; then sleep 30; exit 0; fi\n" +
		"exec '" + realGit + "' \"$@\"\n"
	fakeclaude.WriteExecutable(t, filepath.Join(dir, "git"), wrapper)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run is still running 5s after a worktree remove limit of 500ms")
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

// failingPostCheckoutHook installs a post-checkout hook in f's clone that exits 1 while the returned flag file exists.
func failingPostCheckoutHook(t *testing.T, f fixture) string {
	t.Helper()
	flag := filepath.Join(t.TempDir(), "fail")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	hook := "#!/bin/sh\nif [ -e '" + flag + "' ]; then echo 'hook refuses' >&2; exit 1; fi\n"
	hooks := filepath.Join(f.clone, ".git", "hooks")
	fakeclaude.WriteExecutable(t, filepath.Join(hooks, "post-checkout"), hook)
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	return flag
}

func branchExists(t *testing.T, clone, branch string) bool {
	t.Helper()
	err := exec.CommandContext(t.Context(), "git", "-C", clone, "rev-parse", "--verify", "--quiet",
		"refs/heads/"+branch).Run()
	return err == nil
}

func TestRunOnce_RemovesTheWorktreeAndNewBranchAFailedAddLeftSoARetryEndsDone(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed on a post-checkout hook that exits 1
	f := newFixture(t, "")
	flag := failingPostCheckoutHook(t, f)
	fakeClaude(t, f.engine, "true")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detail(t, f.store)
	_, folderErr := os.Stat(filepath.Join(f.home, "checkouts", "G-1"))
	branchLeft := branchExists(t, f.clone, branch)

	// When the hook is fixed and G-1 is retried and run once more
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.Retry(t.Context(), "g", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the first run failed adding the worktree and left neither folder nor branch, and the new run is done
	if failed.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(failed.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("first run = %+v, want failed adding the worktree", failed.Run)
	}
	if !errors.Is(folderErr, fs.ErrNotExist) {
		t.Errorf("worktree folder after the failed add: %v, want it gone", folderErr)
	}
	if branchLeft {
		t.Error("the branch is still there after the failed add")
	}
	d := detail(t, f.store)
	if d.Run.ID == failed.Run.ID || d.Run.Status != factory.RunDone {
		t.Errorf("latest run = %+v, want a new done run", d.Run)
	}
}

func TestRunOnce_KeepsABranchThatExistedBeforeAFailedAdd(t *testing.T) {
	t.Parallel()

	// Given a branch the branch someone else made with its own commit, and a post-checkout hook that exits 1
	f := newFixture(t, "")
	gitIn(t, f.clone, "checkout", "--quiet", "-b", branch)
	gitIn(t, f.clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "someone else's work")
	theirs := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "HEAD"))
	gitIn(t, f.clone, "checkout", "--quiet", "-")
	failingPostCheckoutHook(t, f)
	fakeClaude(t, f.engine, "true")

	// When the engine runs G-1's first run
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed and the branch still points at its own commit
	d := detail(t, f.store)
	if d.Run.Status != factory.RunFailed {
		t.Errorf("run = %+v, want failed", d.Run)
	}
	if tip := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", branch)); tip != theirs {
		t.Errorf("the branch = %s, want its own commit %s", tip, theirs)
	}
}

func TestRunOnce_KeepsAWorktreeThatWasAtItsPathBeforeAFailedAdd(t *testing.T) {
	t.Parallel()

	// Given a worktree someone else added at G-1's worktree path, holding an edit not yet committed
	f := newFixture(t, "")
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", worktree)
	edit := filepath.Join(worktree, "edit.txt")
	if err := os.WriteFile(edit, []byte("work in progress"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.engine, "true")

	// When the engine runs G-1, whose worktree add refuses the occupied path
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed adding the worktree and the edit is still there
	d := detail(t, f.store)
	if d.Run.Status != factory.RunFailed || !strings.HasPrefix(d.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("run = %+v, want failed adding the worktree", d.Run)
	}
	if data, err := os.ReadFile(edit); err != nil || string(data) != "work in progress" {
		t.Errorf("edit = %q, %v, want it kept", data, err)
	}
}

func TestRunOnce_KeepsACheckoutThatWasAtASpawnsPathBeforeAFailedAdd(t *testing.T) {
	t.Parallel()

	// Given G-1 at build waiting on a queued review, and a checkout someone else added at the review's path, holding an
	// edit not yet committed
	f := newFixture(t, "")
	withSpawns(t, f)
	review := spawnerWaitingOn(t, f, false)
	checkout := filepath.Join(f.home, "checkouts", fmt.Sprintf("G-1-spawn-%d", review))
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", checkout)
	edit := filepath.Join(checkout, "edit.txt")
	if err := os.WriteFile(edit, []byte("work in progress"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitingSpawner(t, f.engine, "finish_ok")

	// When the engine runs the review, whose checkout add refuses the occupied path
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review failed adding its checkout and the edit is still there
	runs := runsOfG1(t, f)
	if len(runs) < 2 || runs[1].Status != factory.RunFailed ||
		!strings.HasPrefix(runs[1].FailureReason, "Could not add a git worktree for G-1's spawned agent") {
		t.Errorf("runs = %+v, want the review failed adding its checkout", runs)
	}
	if data, err := os.ReadFile(edit); err != nil || string(data) != "work in progress" {
		t.Errorf("edit = %q, %v, want it kept", data, err)
	}
}

// gitAddRefusal is the first line git prints when git worktree add with args, which name an occupied path, refuses.
func gitAddRefusal(t *testing.T, clone string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone, "worktree", "add"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("git worktree add %v succeeded, want it refused", args)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return first
}

func TestRunOnce_StoresGitsFirstLineWhenTheWorktreeAddFails(t *testing.T) {
	t.Parallel()

	// Given a worktree someone else added at G-1's worktree path
	f := newFixture(t, "")
	worktree := filepath.Join(f.home, "checkouts", "G-1")
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", worktree)
	fakeClaude(t, f.engine, "true")

	// When the engine runs G-1, whose worktree add refuses the occupied path
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed with the worktree's reason and git's first line
	want := "Could not add a git worktree for G-1: " + gitAddRefusal(t, f.clone, "-b", branch, worktree)
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %s %q, want failed with %q", d.Run.Status, d.Run.FailureReason, want)
	}
}

func TestRunOnce_StoresGitsFirstLineWhenASpawnsCheckoutAddFails(t *testing.T) {
	t.Parallel()

	// Given G-1 at build waiting on a queued review, and a checkout someone else added at the review's path
	f := newFixture(t, "")
	withSpawns(t, f)
	review := spawnerWaitingOn(t, f, false)
	checkout := filepath.Join(f.home, "checkouts", fmt.Sprintf("G-1-spawn-%d", review))
	gitIn(t, f.clone, "worktree", "add", "--quiet", "--detach", checkout)
	waitingSpawner(t, f.engine, "finish_ok")

	// When the engine runs the review, whose checkout add refuses the occupied path
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review failed with the spawned agent's reason and git's first line
	want := "Could not add a git worktree for G-1's spawned agent: " + gitAddRefusal(t, f.clone, "--detach", checkout)
	runs := runsOfG1(t, f)
	if len(runs) < 2 || runs[1].Status != factory.RunFailed || runs[1].FailureReason != want {
		t.Errorf("runs = %+v, want the review failed with %q", runs, want)
	}
}

func TestRunOnce_RemovesALeftoverFolderAtTheWorktreePathAndAddsTheWorktree(t *testing.T) {
	t.Parallel()

	// Given a folder git doesn't know as a worktree at G-1's worktree path, with a file in it
	f := newFixture(t, "")
	leftover := filepath.Join(f.home, "checkouts", "G-1", "web", ".vite")
	if err := os.MkdirAll(leftover, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(leftover, "deps.json")
	if err := os.WriteFile(stale, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.engine, "")

	// When the engine runs G-1
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done and the leftover file is gone
	d := detail(t, f.store)
	if d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat leftover file = %v, want it gone", err)
	}
}

func TestRunOnce_KeepsAFileThatIsAtTheWorktreePath(t *testing.T) {
	t.Parallel()

	// Given a regular file, not a folder, at G-1's worktree path
	f := newFixture(t, "")
	file := filepath.Join(f.home, "checkouts", "G-1")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.engine, "true")

	// When the engine runs G-1
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed adding the worktree and the file is still there
	d := detail(t, f.store)
	if d.Run.Status != factory.RunFailed || !strings.HasPrefix(d.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("run = %+v, want failed adding the worktree", d.Run)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "notes" {
		t.Errorf("file = %q, %v, want it kept", data, err)
	}
}

func TestRetry_EndsDoneAfterRecordingTheNewBranchFailedOnce(t *testing.T) {
	t.Parallel()

	// Given a store whose first record of a made branch fails, and a claude that succeeds
	var calls atomic.Int32
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.markBranchMade = func(ctx context.Context, runID int64) error {
			if calls.Add(1) == 1 {
				return errors.New("database is locked")
			}
			return fs.Store.MarkBranchMade(ctx, runID)
		}
	})
	fakeClaude(t, f.engine, "")
	if err := f.engine.RunOnce(t.Context()); err == nil {
		t.Fatal("first RunOnce = nil, want the store failure")
	}
	failed := detail(t, f.store)

	// When G-1 is retried and run once more
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the first run failed and the retry made the branch afresh and ended done
	if failed.Run.Status != factory.RunFailed {
		t.Errorf("first run = %+v, want failed", failed.Run)
	}
	if d := detail(t, f.store); d.Run.ID == failed.Run.ID || d.Run.Status != factory.RunDone {
		t.Errorf("latest run = %+v, want a new done run", d.Run)
	}
}

func TestRetry_EndsDoneAfterAFailedAddIntoAnEmptyFolderAtTheWorktreePath(t *testing.T) {
	t.Parallel()

	// Given an empty folder at G-1's worktree path and G-1 whose first run failed on a post-checkout hook that exits 1
	f := newFixture(t, "")
	if err := os.MkdirAll(filepath.Join(f.home, "checkouts", "G-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	flag := failingPostCheckoutHook(t, f)
	fakeClaude(t, f.engine, "")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detail(t, f.store)

	// When the hook is fixed and G-1 is retried and run once more
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the first run failed and the retry ended done
	if failed.Run.Status != factory.RunFailed {
		t.Errorf("first run = %+v, want failed", failed.Run)
	}
	if d := detail(t, f.store); d.Run.ID == failed.Run.ID || d.Run.Status != factory.RunDone {
		t.Errorf("latest run = %+v, want a new done run", d.Run)
	}
}

func TestRunOnce_StopsABackgroundProcessTheAgentLeftBehind(t *testing.T) {
	t.Parallel()

	// Given a claude that starts a background sleep working outside its worktree, then finishes and exits as usual
	f := newFixture(t, "")
	outside := t.TempDir()
	pidFile := filepath.Join(outside, "child")
	fakeClaude(t, f.engine, "(cd '"+outside+"' && exec sleep 300 >/dev/null 2>&1) & echo $! > '"+pidFile+"'")
	t.Cleanup(func() {
		if pid, err := os.ReadFile(pidFile); err == nil {
			_ = exec.CommandContext(context.Background(), "kill", "-9", strings.TrimSpace(string(pid))).Run()
		}
	})

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the background sleep is no longer running
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("claude did not start its child: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, strings.TrimSpace(string(pid))) {
		if time.Now().After(deadline) {
			t.Fatalf("claude's background sleep %s is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunOnce_FailsTheRunWithAnUnknownOutcomeWhenThePrepareActionsAnswerIsLost(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting, actions answered within 300 ms, a runner that loses the answer of every prepare action, and a
	// claude that counts its calls
	f := newFixture(t, "")
	f.engine.ActionLimit = 300 * time.Millisecond
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionPrepare }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed saying the worktree's outcome is unknown, claude never ran and no run is left running
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(d.Run.FailureReason, "Could not add a git worktree for G-1: ") ||
		!strings.Contains(d.Run.FailureReason, engine.ErrOutcomeUnknown.Error()) {
		t.Fatalf("run = %+v, want failed saying the worktree's outcome is unknown", d.Run)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
	running, err := f.store.ListRunningRuns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 0 {
		t.Errorf("running runs = %+v, want none", running)
	}
}

func TestSpawn_PreparesTheWorktreeOfASpawnWithAPlaceWhileEveryPlaceIsTakenByATurnThatDoesNotEnd(t *testing.T) {
	t.Parallel()

	// Given a runner of 2 places, G-1 at build, a build agent that spawns an implement agent and then holds its turn
	// until released, and an implement agent that notes the branch it starts on and holds its turn until released
	f := newFixture(t, "")
	withWritingSpawns(t, f)
	f.setPlaces(t, 2)
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	hold := "while [ ! -e '" + release + "' ]; do sleep 0.01; done\n"
	spawningClaude(t, f.engine,
		"tool spawn '"+implementSpawnArgs+"' '"+dir+"/spawn'\n"+hold+"finish_ok",
		"git symbolic-ref --short HEAD > '"+dir+"/implement-start.part'\n"+
			"mv '"+dir+"/implement-start.part' '"+dir+"/implement-start'\n"+hold+"finish_ok")

	// When the engine runs until the implement agent has started
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	t.Cleanup(func() {
		if err := os.WriteFile(release, nil, 0o600); err != nil {
			t.Error(err)
		}
		if err := <-ran; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("RunOnce: %v", err)
		}
	})
	started := waitForFile(filepath.Join(dir, "implement-start"))

	// Then the implement agent started in its prepared worktree on its own branch
	if started != nil {
		t.Fatalf("the implement agent did not start while both places were taken: %v", started)
	}
	if got := readNote(t, dir, "implement-start"); got != implementBranch {
		t.Errorf("implement started on %q, want %q", got, implementBranch)
	}
}

func TestRetry_PreparesTheWorktreeAgainAfterTheFirstPrepareWasMadeButItsAnswerLost(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed because the runner made its worktree and branch but lost the prepare's answer,
	// with actions answered within 3s, long enough that only the lost answer runs out of it
	f := newFixture(t, "")
	f.engine.ActionLimit = 3 * time.Second
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, nth int) bool { return req.Kind == runner.ActionPrepare && nth == 1 }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	fakeClaude(t, f.engine, "")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunFailed {
		t.Fatalf("run = %+v, want failed", r)
	}

	// When the person retries the work item and the engine runs once
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retry's run is done
	if r := detail(t, f.store).Run; r == nil || r.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestRetry_FailsTheRunWhenItsBranchCannotBeFoundAtItsStart(t *testing.T) {
	t.Parallel()

	// Given G-1, whose failed first run made its branch, retried while the first lookup of its branch fails
	f := newFixture(t, "")
	fakeClaudeScript(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	fakeClaude(t, f.engine, "")
	gate := newGatedActions(f.engine)
	gate.fail = func(req runner.ActionRequest, nth int) string {
		if req.Kind == runner.ActionFindBranch && nth == 1 {
			return "fetch failed for a moment"
		}
		return ""
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs the retry
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the retry failed naming the lookup, rather than going on with a grant that names no branch
	want := "Could not find the branch of G-1: fetch failed for a moment"
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %s %q, want failed with %q", d.Run.Status, d.Run.FailureReason, want)
	}
}

func TestRunOnce_FailsTheRunAtTheTimeLimitWhenItCameWhileTheFolderWasBeingPrepared(t *testing.T) {
	t.Parallel()

	// Given G-1 at a station with a time limit of 2s, a runner whose prepare action's answer never reaches the engine,
	// a wait for that answer that ends a second before the time limit, and a claude that counts its calls
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Second
	f.engine.ActionTimersFireEarly(runner.ActionPrepare, time.Second)
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool { return req.Kind == runner.ActionPrepare }
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed at the time limit and claude never ran
	d := detail(t, f.store)
	want := "stopped at the time limit of 2s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestSpawn_FailsTheSpawnAtTheTimeLimitWhenItCameWhileItsFolderWasBeingPrepared(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a review with a time limit of 2s and waits, a runner whose review's
	// prepare action's answer never reaches the engine, a wait for that answer that ends a second before the time
	// limit, and a review agent that would finish approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.engine.Definition.Current().Factories[0].Stations[1].TimeLimit = 2 * time.Second
	f.engine.ActionTimersFireEarly(runner.ActionPrepare, time.Second)
	gate := newGatedActions(f.engine)
	gate.drop = func(req runner.ActionRequest, _ int) bool {
		return req.Kind == runner.ActionPrepare && req.Folder.SpawnRunID != 0
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 2, gate)
	failingSpawnClaude(t, f.engine, t.TempDir(), "finish '"+approvedArgs+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review run failed at its time limit
	want := "stopped at the time limit of 2s"
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[1].Status != factory.RunFailed || runs[1].FailureReason != want {
		t.Errorf("runs = %+v, want build and a review failed with %q", runs, want)
	}
}

func TestRetry_GoesOnFromTheCommitAFirstRunMadeAsSchematicxWhenGitNamesNobody(t *testing.T) {
	// Given no global or system git settings, an old clone that names nobody to commit as, and a claude whose first
	// turn commits on the work item's branch and fails, and whose next notes the commit it starts on and finishes
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	f := newFixture(t, "")
	dir := t.TempDir()
	first, seen := filepath.Join(dir, "first"), filepath.Join(dir, "seen")
	fakeClaudeScript(t, f.engine, "if [ ! -e '"+first+"' ]; then\ntouch '"+first+"'\n"+
		"git commit --quiet --allow-empty -m 'first run' || exit 2\nexit 1\nfi\n"+
		"git rev-parse HEAD > '"+seen+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	failed := detail(t, f.store)
	commit := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "refs/heads/"+branch))

	// When G-1 is retried and run once more
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the first run failed with a commit by Schematicx on the branch, and the retry started on it and ended done
	if failed.Run.Status != factory.RunFailed {
		t.Errorf("first run = %+v, want failed", failed.Run)
	}
	if got := strings.TrimSpace(gitIn(t, f.clone, "log", "-1", "--format=%s: %an <%ae> %cn <%ce>", commit)); got !=
		"first run: Schematicx <schematicx@example.com> Schematicx <schematicx@example.com>" {
		t.Errorf("branch's commit = %q, want the first run's by Schematicx", got)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("read the commit the retry saw: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != commit {
		t.Errorf("retry started on %s, want the first run's commit %s", got, commit)
	}
	if d := detail(t, f.store); d.Run.ID == failed.Run.ID || d.Run.Status != factory.RunDone {
		t.Errorf("latest run = %+v, want a new done run", d.Run)
	}
}
