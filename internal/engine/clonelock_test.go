package engine_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/worktree"
)

// holdClone holds f's clone's lock, as another work item's clean-up does, until the returned release.
func holdClone(t *testing.T, f fixture) func() {
	t.Helper()
	unlock, err := worktree.LockClone(t.Context(), f.clone)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	t.Cleanup(release)
	return release
}

// waitForActiveRun waits until f's engine has a run going and answers its ID.
func waitForActiveRun(t *testing.T, f fixture) int64 {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if ids := f.engine.ActiveRuns(); len(ids) == 1 {
			return ids[0]
		}
		if time.Now().After(deadline) {
			t.Fatal("no run started within 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const cloneWaitMessage = "the run waits for the clone outside its time limit"

// logged makes eng log to a handler that closes the answered channel once eng logs message msg, at any level.
func logged(eng *engine.Engine, msg string) <-chan struct{} {
	h := &signalHandler{Handler: eng.Logger.Handler(), msg: msg, seen: make(chan struct{})}
	eng.Logger = slog.New(h)
	return h.seen
}

type signalHandler struct {
	slog.Handler
	msg  string
	once sync.Once
	seen chan struct{}
}

func (h *signalHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *signalHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.once.Do(func() { close(h.seen) })
	}
	if !h.Handler.Enabled(ctx, r.Level) {
		return nil
	}
	return h.Handler.Handle(ctx, r)
}

func TestRunOnce_StartsTheAgentWhenTheClonesLockIsHeldPastTheRunsTimeLimit(t *testing.T) {
	// Given a station with a time limit of 1s, a claude that records its call, and the clone's lock held by another
	// work item's clean-up
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	release := holdClone(t, f)

	// When the engine runs once and the lock is released 2s after the run started
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	waitForActiveRun(t, f)
	time.Sleep(2 * time.Second)
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s after the lock was released")
	}

	// Then the agent ran and the run is done
	if _, err := os.Stat(calls); err != nil {
		t.Errorf("claude calls file: %v, want claude run", err)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

// runOnceInBackground runs f's engine once in the background, waits until its run is going, and answers a channel that
// receives RunOnce's error.
func runOnceInBackground(t *testing.T, f fixture) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	waitForActiveRun(t, f)
	return done
}

// assertRunDoneByAgent waits up to 10s for done and checks that the agent recorded a call in calls and the run is done.
func assertRunDoneByAgent(t *testing.T, f fixture, done <-chan error, calls string) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s after the lock was released")
	}
	if _, err := os.Stat(calls); err != nil {
		t.Errorf("claude calls file: %v, want claude run", err)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRetry_StartsTheAgentWhenTheClonesLockIsHeldPastTheTimeLimitWhileItsBranchIsOnlyOnOrigin(t *testing.T) {
	// Given G-1, whose failed first run made its branch, which is now only on origin, retried at a station with a time
	// limit of 1s, a claude that records its call, and the clone's lock held by another work item's clean-up
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	fakeClaudeScript(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	branch := "schematicx/G-1-label-the-button"
	gitIn(t, f.clone, "push", f.origin, branch)
	gitIn(t, f.clone, "branch", "-D", branch)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	release := holdClone(t, f)

	// When the engine runs the retry and the lock is released 2s after the run started
	done := runOnceInBackground(t, f)
	time.Sleep(2 * time.Second)
	release()

	// Then the agent ran and the run is done
	assertRunDoneByAgent(t, f, done, calls)
}

func TestRunOnce_StartsTheAgentWhenASecondCleanUpTakesTheClonesLockAfterTheFirstPastTheTimeLimit(t *testing.T) {
	// Given a station with a time limit of 1s, a claude that records its call, and the clone's lock held by another
	// work item's clean-up
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	release := holdClone(t, f)

	// When the engine runs once, a second clean-up waits for the lock 2s after the run started and holds it for 2s
	// once the first releases it
	done := runOnceInBackground(t, f)
	time.Sleep(2 * time.Second)
	second := make(chan struct{})
	go func() {
		defer close(second)
		unlock, err := worktree.LockClone(t.Context(), f.clone)
		if err != nil {
			return
		}
		time.Sleep(2 * time.Second)
		unlock()
	}()
	time.Sleep(100 * time.Millisecond)
	release()

	// Then the agent ran and the run is done
	assertRunDoneByAgent(t, f, done, calls)
	<-second
}

func TestStopRun_EndsARunWaitingForTheClonesLockBeforeItsAgentStarts(t *testing.T) {
	t.Parallel()

	// Given a run waiting for the clone's lock, held by another work item's clean-up, and a claude that records its call
	f := newFixture(t, "")
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	release := holdClone(t, f)
	waiting := logged(f.engine, cloneWaitMessage)
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	runID := waitForActiveRun(t, f)
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not wait for the clone within 5s")
	}

	// When the run is stopped while the lock is still held
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := f.engine.StopRun(stopCtx, runID, "It looks stuck", nil)
	// Then the stop is accepted, the run ends while the lock is still held, failed with its reason, and the agent never
	// ran
	if err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("RunOnce: %v", runErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped run is still running 10s later while the lock is held")
	}
	release()
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed ||
		d.Run.FailureReason != "It looks stuck" {
		t.Errorf("run = %+v, want failed with %q", d.Run, "It looks stuck")
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

func TestRetry_StartsTheAgentWhenTheRunBeforeItWasStoppedWhileWaitingForTheClonesLock(t *testing.T) {
	// Given G-1 at a station with a time limit of 1s, whose failed first run made its branch, now only on origin, whose
	// retry was stopped while it waited for the clone's lock, held by another work item's clean-up, and retried again,
	// and a claude that records its call
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	fakeClaudeScript(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	branch := "schematicx/G-1-label-the-button"
	gitIn(t, f.clone, "push", f.origin, branch)
	gitIn(t, f.clone, "branch", "-D", branch)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	release := holdClone(t, f)
	waiting := logged(f.engine, cloneWaitMessage)
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	runID := waitForActiveRun(t, f)
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not wait for the clone within 5s")
	}
	waitForTakenCloneWait(t, f, runID)
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := f.engine.StopRun(stopCtx, runID, "It looks stuck", nil); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped run is still running 10s later")
	}
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the engine runs the retry and the lock is released 2s after it started, past its time limit
	retried := runOnceInBackground(t, f)
	time.Sleep(2 * time.Second)
	release()

	// Then the agent ran and the run is done
	assertRunDoneByAgent(t, f, retried, calls)
}

func TestRetry_GivesTheAgentTheWholeTimeLimitAfterAShortWaitForTheClonesLock(t *testing.T) {
	// Given G-1, whose failed first run made its branch, which is now only on origin, retried at a station with a time
	// limit of 2s, a claude that takes 1s and records its call, and the clone's lock held by another work item's
	// clean-up
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Second
	fakeClaudeScript(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	branch := "schematicx/G-1-label-the-button"
	gitIn(t, f.clone, "push", f.origin, branch)
	gitIn(t, f.clone, "branch", "-D", branch)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "sleep 1\necho call >> '"+calls+"'")
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	release := holdClone(t, f)

	// When the engine runs the retry and the lock is released 1.5s after the run started, within its time limit
	done := runOnceInBackground(t, f)
	time.Sleep(1500 * time.Millisecond)
	release()

	// Then the agent ran and the run is done
	assertRunDoneByAgent(t, f, done, calls)
}

func TestRunOnce_FailsAtTheTimeLimitWhenItsFetchHangsWhileAnotherGitCallWaitsForTheClone(t *testing.T) {
	// Given a station with a time limit of 1s, a fetch that hangs until its context ends, and a claude that records
	// its call
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Second
	fetching := make(chan struct{})
	var once sync.Once
	workOf(t, f.engine).Fetch = func(ctx context.Context, _, _ string, _ time.Duration, _ ...string) (string, error) {
		once.Do(func() { close(fetching) })
		<-ctx.Done()
		return "", context.Cause(ctx)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, f.engine, "echo call >> '"+calls+"'")

	// When the engine runs once and another work item's clean-up waits for the clone's lock during the run's fetch and
	// holds it from then on
	done := runOnceInBackground(t, f)
	select {
	case <-fetching:
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not fetch within 5s")
	}
	go func() {
		unlock, err := worktree.LockClone(t.Context(), f.clone)
		if err != nil {
			return
		}
		<-t.Context().Done()
		unlock()
	}()

	// Then the run ends failed at its time limit and the agent never ran
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s later")
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunFailed ||
		d.Run.FailureReason != "stopped at the time limit of 1s" {
		t.Errorf("run = %+v, want failed at the time limit of 1s", d.Run)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
}

// waitForTakenCloneWait waits until a runner took run runID's wait for the clone.
func waitForTakenCloneWait(t *testing.T, f fixture, runID int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		jobs, err := f.store.JobsOfRun(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.Holder != "" && strings.Contains(string(j.Request), `"`+string(runner.ActionWaitClone)+`"`) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no runner took the run's wait for the clone within 5s")
}
