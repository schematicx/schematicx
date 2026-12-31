package engine_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// failFirstTmpRemoval makes eng's first removal of a folder that exists under <home>/tmp fail with err; every removal
// after it, of that folder too, works as usual.
func failFirstTmpRemoval(t *testing.T, eng *engine.Engine, err error) {
	t.Helper()
	var once sync.Once
	failTmpRemoval(t, eng, func(string) bool {
		refused := false
		once.Do(func() { refused = true })
		return refused
	}, err)
}

// keepFailingFirstTmpRemoval makes eng's removal of the first folder that exists under <home>/tmp it removes fail with
// err every time; other folders are removed as usual.
func keepFailingFirstTmpRemoval(t *testing.T, eng *engine.Engine, err error) {
	t.Helper()
	var mu sync.Mutex
	first := ""
	failTmpRemoval(t, eng, func(dir string) bool {
		mu.Lock()
		defer mu.Unlock()
		if first == "" {
			first = dir
		}
		return dir == first
	}, err)
}

func cleanupsLeft(t *testing.T, f fixture) []factory.Cleanup {
	t.Helper()
	left, err := f.store.Cleanups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return left
}

func TestCleanup_RemovesATmpFolderWhoseRemovalFailedAtTheRunsEndOnTheNextTry(t *testing.T) {
	t.Parallel()

	// Given G-1's run, done, whose temporary folder's removal failed once at its end
	f := newFixture(t, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	fakeClaude(t, f.engine, "")
	failFirstTmpRemoval(t, f.engine, errors.New("device busy"))
	runOnce(t, f.engine)
	dir := filepath.Join(f.home, "tmp", strconv.FormatInt(detail(t, f.store).Run.ID, 10))
	if left := cleanupsLeft(t, f); len(left) != 1 || left[0].Kind != factory.CleanupReleaseTmp {
		t.Fatalf("clean-ups after the run = %+v, want its temporary folder's removal", left)
	}

	// When the engine's clock moves past the next try and the engine wakes
	clock.set(now.Add(engine.FirstCleanupRetry + time.Second))
	runOnce(t, f.engine)

	// Then the folder is gone and no clean-up is left
	assertGone(t, dir)
	if left := cleanupsLeft(t, f); len(left) != 0 {
		t.Errorf("clean-ups = %+v, want none", left)
	}
}

func TestCleanup_KeepsAFailingRemovalUntilItsNextTry(t *testing.T) {
	t.Parallel()

	// Given G-1's run, done, whose temporary folder's removal failed at its end
	f := newFixture(t, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	fakeClaude(t, f.engine, "")
	failFirstTmpRemoval(t, f.engine, errors.New("device busy"))
	runOnce(t, f.engine)

	// When the engine wakes before the next try
	clock.set(now.Add(engine.FirstCleanupRetry - time.Second))
	runOnce(t, f.engine)

	// Then the removal is still owed, with the one failure
	left := cleanupsLeft(t, f)
	if len(left) != 1 || left[0].Attempts != 1 || !strings.Contains(left[0].LastError, "device busy") ||
		!left[0].NextTry.Equal(now.Add(engine.FirstCleanupRetry)) {
		t.Errorf("clean-ups = %+v, want the removal with 1 failed attempt due at %v", left,
			now.Add(engine.FirstCleanupRetry))
	}
}

func TestCleanup_DoublesTheWaitAfterEachFailureUpToAnHour(t *testing.T) {
	t.Parallel()

	// Given G-1's run, done, whose temporary folder's removal keeps failing
	f := newFixture(t, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	fakeClaude(t, f.engine, "")
	keepFailingFirstTmpRemoval(t, f.engine, errors.New("device busy"))
	runOnce(t, f.engine)

	// When the engine wakes at each next try eight times
	var waits []time.Duration
	for range 8 {
		at := cleanupsLeft(t, f)[0].NextTry
		clock.set(at)
		runOnce(t, f.engine)
		waits = append(waits, cleanupsLeft(t, f)[0].NextTry.Sub(at))
	}

	// Then each wait doubles from two minutes and stops at an hour
	want := []time.Duration{
		2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour,
		time.Hour,
	}
	if diff := cmp.Diff(want, waits); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
}

func TestCleanup_LetsTheWorkItemMoveOnWhileARemovalKeepsFailing(t *testing.T) {
	t.Parallel()

	// Given G-1 at a, leading to b, and the removal of a's run's temporary folder failing every time
	f := newFixture(t, "")
	withStations(t, f, station("a", to("b")), station("b", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
	keepFailingFirstTmpRemoval(t, f.engine, errors.New("device busy"))

	// When the engine runs once
	runOnce(t, f.engine)

	// Then b's agent ran, its folder's actions answered, and its run is done, while a's removal is still owed
	want := []visit{
		{Station: "a", Number: 1, Status: factory.RunDone, Next: "b"},
		{Station: "b", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("visits (-want +got):\n%s", diff)
	}
	left := cleanupsLeft(t, f)
	if len(left) != 1 || left[0].RunID != firstRunID(t, f) || !strings.Contains(left[0].LastError, "device busy") {
		t.Errorf("clean-ups = %+v, want a's failing removal", left)
	}
}

func firstRunID(t *testing.T, f fixture) int64 {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs of G-1 = %v, %v", runs, err)
	}
	return runs[0].ID
}

func TestRecover_CarriesOutACleanupLeftFromBeforeTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1's run, done, whose temporary folder's removal failed at its end, and a restart past its next try
	f := newFixture(t, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	fakeClaude(t, f.engine, "")
	failFirstTmpRemoval(t, f.engine, errors.New("device busy"))
	runOnce(t, f.engine)
	dir := filepath.Join(f.home, "tmp", strconv.FormatInt(detail(t, f.store).Run.ID, 10))
	if left := cleanupsLeft(t, f); len(left) != 1 {
		t.Fatalf("clean-ups before the restart = %+v, want the failed removal", left)
	}
	clock.set(now.Add(engine.FirstCleanupRetry + time.Second))
	restarted := restartedEngine(t, f)

	// When the restarted engine recovers and its clean-ups have been tried
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	restarted.WaitForCleanups()

	// Then the folder is gone and no clean-up is left
	assertGone(t, dir)
	if left := cleanupsLeft(t, f); len(left) != 0 {
		t.Errorf("clean-ups = %+v, want none", left)
	}
}

func TestRecover_KeepsItsCleanupsUntilARunnerIsAnnounced(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running and an engine with no runner announced
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	startRunningRun(t, f)

	// When the engine recovers
	err := f.engine.Recover(t.Context())
	// Then it returns at once, owing the run's read folder and worktree removals, the prune and the temporary folders'
	// removal
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	var kinds []factory.CleanupKind
	for _, c := range cleanupsLeft(t, f) {
		kinds = append(kinds, c.Kind)
	}
	want := []factory.CleanupKind{
		factory.CleanupRelease, factory.CleanupRemove, factory.CleanupRemoveLeftovers, factory.CleanupPrune,
	}
	if diff := cmp.Diff(want, kinds); diff != "" {
		t.Errorf("clean-ups (-want +got):\n%s", diff)
	}
}

func TestCleanup_PutsOffARemovalOfEveryTmpFolderThatFailedOnceWhileARunIsRunningAndCarriesItOutAfter(t *testing.T) {
	t.Parallel()

	// Given a folder left under <home>/tmp whose removal at the restart failed once, and then a run of G-1 running
	f := newFixture(t, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	dir := filepath.Join(f.home, "tmp", "9")
	mustWrite(t, filepath.Join(dir, "file"), "x")
	failFirstTmpRemoval(t, f.engine, errors.New("device busy"))
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	f.engine.WaitForCleanups()
	runID := startRunOf(t, f, 1)

	// When the engine sends its due clean-ups past the next try while the run is running, and again past the try
	// after that once the run has ended
	clock.set(now.Add(engine.FirstCleanupRetry + time.Second))
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.WaitForCleanups()
	whileRunning := cleanupsLeft(t, f)
	if _, err := f.store.EndRun(t.Context(), runID, factory.RunDone, "", now); err != nil {
		t.Fatal(err)
	}
	clock.set(now.Add(engine.MaxCleanupRetry))
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.WaitForCleanups()

	// Then the removal was still owed while the run was running, and the folder is gone after
	if len(whileRunning) != 1 || whileRunning[0].Kind != factory.CleanupRemoveLeftovers {
		t.Errorf("clean-ups while the run was running = %+v, want the removal of every temporary folder", whileRunning)
	}
	assertGone(t, dir)
}

func TestCleanup_TakesOneOfARunsFolderRemovalsOnlyOnceTheOtherWasAnswered(t *testing.T) {
	t.Parallel()

	// Given G-1, and a runner that holds the answers to the removals of a run's folders until the test lets them go
	f := newFixture(t, "")
	held, release := releaser(t)
	gate := newGatedActions(f.engine)
	removal := func(kind runner.ActionKind) bool {
		return kind == runner.ActionRelease || kind == runner.ActionReleaseTmp
	}
	gate.hold = func(req runner.ActionRequest) <-chan struct{} {
		if removal(req.Kind) {
			return held
		}
		return nil
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	fakeClaude(t, f.engine, "")

	// When the engine runs G-1 to its end and the first removal of its folders is taken
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	first := receive(t, gate.taken, "taken action")
	for !removal(first.Kind) {
		first = receive(t, gate.taken, "taken action")
	}

	// Then no other action of G-1 is taken while it is held, and the other removal is taken once it was answered
	select {
	case req := <-gate.taken:
		t.Errorf("%s was taken while %s was held", actionName(req), actionName(first))
	case <-time.After(300 * time.Millisecond):
	}
	release()
	if err := receive(t, ran, "end of RunOnce"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	other := runner.ActionRelease
	if first.Kind == runner.ActionRelease {
		other = runner.ActionReleaseTmp
	}
	log := gate.logged()
	answered, second := slices.Index(log, "answer "+actionName(first)), slices.Index(log, "take "+string(other)+" G-1/0")
	if answered < 0 || second < answered {
		t.Errorf("log = %v, want %s taken after %s was answered", log, other, actionName(first))
	}
}

func TestRun_ReturnsAtShutdownWhileARunnerHoldsACleanupAndKeepsItForTheNextStart(t *testing.T) {
	t.Parallel()

	// Given an engine running with the clean-ups of a run left from before a restart, one of them taken by remote-1,
	// which never answers it
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	startRunningRun(t, f)
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.Announce(t.Context(), "remote-1", runner.Announcement{Places: 1}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	defer stop()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		f.engine.Run(ctx)
	}()
	take, cancelTake := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelTake()
	if _, _, took, err := f.engine.TakeAction(take, "remote-1"); !took || err != nil {
		t.Fatalf("take a clean-up = %t, %v; want one", took, err)
	}

	// When the engine shuts down
	stop()

	// Then Run returns without the clean-up's answer, and every clean-up is still stored for the next start
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return while a runner held a clean-up")
	}
	if left := cleanupsLeft(t, f); len(left) != 4 {
		t.Errorf("clean-ups = %+v, want the four left from the restart", left)
	}
}

func TestHeldPlaces_CountsARunsFolderRemovalsUntilTheyAreAnswered(t *testing.T) {
	t.Parallel()

	// Given G-1, and a runner that holds the answers to the removals of a run's folders until the test lets them go
	f := newFixture(t, "")
	held, release := releaser(t)
	gate := newGatedActions(f.engine)
	gate.hold = func(req runner.ActionRequest) <-chan struct{} {
		if req.Kind == runner.ActionRelease || req.Kind == runner.ActionReleaseTmp {
			return held
		}
		return nil
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	fakeClaude(t, f.engine, "")

	// When the engine runs G-1 to its end, which frees the run's place, while a removal of its folders is held
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	receive(t, gate.taken, "taken action")
	waitFor(t, "G-1's run to end and free its place", func() bool {
		run := detail(t, f.store).Run
		return run != nil && run.Status != factory.RunRunning && f.engine.Working() == 0
	})
	whileHeld, err := f.engine.HeldPlaces(t.Context(), runner.DefaultHolder)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := receive(t, ran, "end of RunOnce"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	f.engine.WaitForCleanups()
	after, err := f.engine.HeldPlaces(t.Context(), runner.DefaultHolder)
	if err != nil {
		t.Fatal(err)
	}

	// Then the runner's places count as held while the removal is under way, and as free once it was answered
	if whileHeld == 0 || after != 0 {
		t.Errorf("places held = %d while a removal was held, %d after; want some, then 0", whileHeld, after)
	}
}

func TestHeldPlaces_CountsARunEndingWhileItIsAskedAsHoldingAPlaceOrHavingRemovalsGoing(t *testing.T) {
	t.Parallel()

	// Given G-1, whose run is held as its agent ends, and a runner that holds the answers to the removals of its folders
	f := newFixture(t, "")
	removals, releaseRemovals := releaser(t)
	gate := newGatedActions(f.engine)
	gate.hold = func(req runner.ActionRequest) <-chan struct{} {
		if req.Kind == runner.ActionRelease || req.Kind == runner.ActionReleaseTmp {
			return removals
		}
		return nil
	}
	f.stopJobs()
	f.stopJobs = runJobsThrough(t, f.engine, 1, gate)
	fakeClaude(t, f.engine, "")
	ending := make(chan struct{}, 1)
	goOn, letItGoOn := releaser(t)
	f.engine.BeforeCallsWait(func() {
		offer(ending, struct{}{})
		<-goOn
	})
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	receive(t, ending, "the agent's end")

	// When the run goes on to end while HeldPlaces is between reading the clean-ups going and the places held
	f.engine.AfterHeldCleanupsRead(func() {
		letItGoOn()
		freed := make(chan struct{})
		go func() {
			for f.engine.Working() != 0 {
				time.Sleep(time.Millisecond)
			}
			close(freed)
		}()
		// The run cannot free its place while HeldPlaces counts, so this waits its whole bound when HeldPlaces is right.
		select {
		case <-freed:
		case <-time.After(time.Second):
		}
	})
	held, err := f.engine.HeldPlaces(t.Context(), runner.DefaultHolder)
	if err != nil {
		t.Fatal(err)
	}
	f.engine.AfterHeldCleanupsRead(nil)
	releaseRemovals()
	if err := receive(t, ran, "end of RunOnce"); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run's place or its removals count as held
	if held == 0 {
		t.Errorf("places held = 0 while the run handed its place to the removals of its folders; want some")
	}
}

// syncBuffer is a bytes.Buffer safe for the engine's goroutines to log to while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSendDueCleanups_SkipsACleanupCarriedOutAfterTheListWasRead(t *testing.T) {
	t.Parallel()

	// Given a due prune that is carried out and deleted right after the list of due clean-ups is read, and an engine
	// counting the actions it sends and logging to a buffer
	var store *sqlite.Store
	var actions atomic.Int32
	f := newFaultFixture(t, func(fs *faultStore) {
		store = fs.Store
		fs.dueCleanups = func(ctx context.Context, at time.Time) ([]factory.Cleanup, error) {
			due, err := fs.Store.DueCleanups(ctx, at)
			for _, c := range due {
				if err := fs.DeleteCleanup(ctx, c.ID); err != nil {
					return nil, err
				}
			}
			return due, err
		}
		fs.createActionJob = func(ctx context.Context, runID int64, ref string, request []byte, deadline,
			at time.Time,
		) (int64, error) {
			actions.Add(1)
			return fs.Store.CreateActionJob(ctx, runID, ref, request, deadline, at)
		}
	})
	if _, err := store.AddCleanup(t.Context(), factory.Cleanup{Kind: factory.CleanupPrune}, now); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When the engine sends its due clean-ups
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.WaitForCleanups()

	// Then no action is sent and nothing is logged as an error
	if n := actions.Load(); n != 0 {
		t.Errorf("actions sent = %d, want 0", n)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("log = %q, want no error", logs.String())
	}
}

func TestSendDueCleanups_LeavesACleanupStoredAfterTheListedOneWasCarriedOut(t *testing.T) {
	t.Parallel()

	// Given a due prune that is carried out and deleted right after the list of due clean-ups is read, after which
	// another prune is stored, and an engine counting the actions it sends
	var store *sqlite.Store
	var actions atomic.Int32
	f := newFaultFixture(t, func(fs *faultStore) {
		store = fs.Store
		fs.dueCleanups = func(ctx context.Context, at time.Time) ([]factory.Cleanup, error) {
			due, err := fs.Store.DueCleanups(ctx, at)
			for _, c := range due {
				if err := fs.DeleteCleanup(ctx, c.ID); err != nil {
					return nil, err
				}
			}
			if _, err := fs.AddCleanup(ctx, factory.Cleanup{Kind: factory.CleanupPrune}, at); err != nil {
				return nil, err
			}
			return due, err
		}
		fs.createActionJob = func(ctx context.Context, runID int64, ref string, request []byte, deadline,
			at time.Time,
		) (int64, error) {
			actions.Add(1)
			return fs.Store.CreateActionJob(ctx, runID, ref, request, deadline, at)
		}
	})
	if _, err := store.AddCleanup(t.Context(), factory.Cleanup{Kind: factory.CleanupPrune}, now); err != nil {
		t.Fatal(err)
	}

	// When the engine sends its due clean-ups
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.WaitForCleanups()

	// Then no action is sent and the prune stored later is still pending
	if n := actions.Load(); n != 0 {
		t.Errorf("actions sent = %d, want 0", n)
	}
	left, err := store.Cleanups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Errorf("clean-ups = %+v, want the prune stored later", left)
	}
}

func TestSendDueCleanups_LogsAStoreFailingToReadWhetherACleanupIsSuperseded(t *testing.T) {
	t.Parallel()

	// Given a due prune, a store failing to read whether a clean-up is superseded, and an engine logging to a buffer
	var store *sqlite.Store
	f := newFaultFixture(t, func(fs *faultStore) {
		store = fs.Store
		fs.cleanupSuperseded = func(context.Context, int64) (bool, error) {
			return false, errors.New("disk I/O error")
		}
	})
	if _, err := store.AddCleanup(t.Context(), factory.Cleanup{Kind: factory.CleanupPrune}, now); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	// When the engine sends its due clean-ups
	if err := f.engine.SendDueCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.engine.WaitForCleanups()

	// Then the failed read is logged as an error
	if !strings.Contains(logs.String(), `level=ERROR msg="read whether a clean-up is superseded"`) {
		t.Errorf("log = %q, want the failed read as an error", logs.String())
	}
}
