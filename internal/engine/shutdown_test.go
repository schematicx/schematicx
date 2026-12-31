package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

func TestRunOnce_LeavesATurnOfASeparateRunnerGoingWhenTheEngineShutsDownForTheRestartToGoOnWith(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder, a runner of its own, took
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)

	// When the engine shuts down, and a restarted engine recovers and remoteHolder finishes the turn
	shutDown()
	if err := <-ran; err == nil || err.Error() != context.Canceled.Error() {
		t.Fatalf("RunOnce = %v, want only %v", err, context.Canceled)
	}
	_, _, _, extendErr := f.engine.ExtendJob(t.Context(), remoteHolder, jobID)
	stillRunning := detail(t, f.store).Run.Status
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	finishTurn(t, eng, jobID, req)
	wait()

	// Then the shut-down engine answered remoteHolder's extension as detached, which the runner sends again, the run
	// stayed running, and the restarted engine ended it done
	if !errors.Is(extendErr, factory.ErrJobDetached) {
		t.Errorf("extension after the shutdown = %v, want %v", extendErr, factory.ErrJobDetached)
	}
	if stillRunning != factory.RunRunning {
		t.Errorf("run after the shutdown = %s, want running", stillRunning)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_AnswersTheLastReportOfATurnLeftToItsRunnerAsDetachedForTheRestartedEngineToStore(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder took and whose agent called finish, and an engine that shut down
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)
	token := req.MCPURL[strings.LastIndex(req.MCPURL, "/")+1:]
	if result := callTool(t, f.engine, token, "finish", fakeclaude.OKFinishArgs); result.IsError {
		t.Fatalf("finish = %+v, want accepted", result)
	}
	shutDown()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce = %v, want %v", err, context.Canceled)
	}

	// When remoteHolder sends the turn's last report to the shut-down engine, then again to the restarted one
	_, _, _, oldErr := f.engine.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	stored, _, _, newErr := eng.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn)
	wait()

	// Then the shut-down engine answered it as detached, and the restarted engine stored it and ended the run done
	if !errors.Is(oldErr, factory.ErrJobDetached) {
		t.Errorf("report to the shut-down engine = %v, want %v", oldErr, factory.ErrJobDetached)
	}
	if newErr != nil || !stored {
		t.Errorf("report to the restarted engine = %t, %v; want stored", stored, newErr)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_EndsARunDoneWhoseLastReportWasStoredAsTheEngineShutDown(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder took and whose agent called finish, and a last report stored just as the
	// engine's shutdown is about to leave the turn to remoteHolder
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)
	token := req.MCPURL[strings.LastIndex(req.MCPURL, "/")+1:]
	if result := callTool(t, f.engine, token, "finish", fakeclaude.OKFinishArgs); result.IsError {
		t.Fatalf("finish = %+v, want accepted", result)
	}
	f.engine.BeforeDetach(func() {
		if _, _, _, err := f.engine.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn); err != nil {
			t.Errorf("last report: %v", err)
		}
	})

	// When the engine shuts down
	shutDown()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce = %v, want %v", err, context.Canceled)
	}

	// Then the shut-down engine ended the run done with that report
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_LeavesATurnStoppedAtItsDeadlineToItsRunnerWhenTheEngineThenShutsDown(t *testing.T) {
	t.Parallel()

	// Given G-1's run on an engine with leases of an hour, whose turn remoteHolder was told to stop at the time limit
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(300*time.Millisecond), true)
	old := engineAfterRestart(t, f)
	old.JobLease = time.Hour
	announce(t, old, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	defer shutDown()
	if err := old.Recover(ctx); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	ran := make(chan error, 1)
	go func() { ran <- old.RunOnce(ctx) }()
	_, _, stop, err := old.ExtendJob(t.Context(), remoteHolder, left.jobID)
	if err != nil || stop == nil || stop.Cause != runner.StopTimeLimit {
		t.Fatalf("extension = %+v, %v; want the time limit's stop", stop, err)
	}

	// When the engine shuts down before the turn's last report, and remoteHolder sends that to the restarted engine
	shutDown()
	select {
	case err := <-ran:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunOnce = %v, want %v", err, context.Canceled)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the engine still waited for the turn 10 s after its shutdown")
	}
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	stored, _ := report(t, eng, left, 2, "two", &runner.TurnEnd{ExitFailed: true, ExitReason: "killed", TimedOut: true})
	wait()

	// Then the restarted engine stored the report and failed the run with the time limit's reason
	d := detail(t, f.store)
	want := "stopped at the time limit of 1h"
	if !stored || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("report stored = %t, run = %+v; want stored and failed with %q", stored, d.Run, want)
	}
}

func TestRun_ReturnsOnceARunItWentOnWithAfterTheRestartHasEnded(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		run  func(context.Context, *engine.Engine)
	}{
		{name: "Run", run: func(ctx context.Context, eng *engine.Engine) { eng.Run(ctx) }},
		{name: "RunOnce", run: func(ctx context.Context, eng *engine.Engine) { _ = eng.RunOnce(ctx) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run going on after a restart, whose agent called finish and whose turn's end comes as the
			// engine runs, with the run's end held for up to a second unless the engine's run returns first
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := engineAfterRestart(t, f)
			eng.RunnerReturnWait = 24 * time.Hour
			ending := make(chan struct{})
			ran := make(chan struct{})
			var once sync.Once
			var returnedFirst atomic.Bool
			eng.BeforeCallsWait(func() {
				once.Do(func() {
					close(ending)
					select {
					case <-ran:
						returnedFirst.Store(true)
					case <-time.After(time.Second):
					}
				})
			})
			announce(t, eng, remoteHolder)
			ctx, shutDown := context.WithCancel(t.Context())
			defer shutDown()
			if err := eng.Recover(ctx); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			callFinish(t, eng, left)
			go func() {
				defer close(ran)
				tt.run(ctx, eng)
			}()
			report(t, eng, left, 2, "two", endOfTurn)
			<-ending

			// When the engine is stopped while the run ends
			shutDown()
			<-ran

			// Then the engine's run returned after the run ended, done
			if returnedFirst.Load() {
				t.Error("the engine's run returned before the run it went on with had ended")
			}
			if d := detail(t, f.store); d.Run.Status != factory.RunDone {
				t.Errorf("run = %+v, want done", d.Run)
			}
		})
	}
}

func TestStopStarting_LeavesAWaitingWorkItemWithoutARun(t *testing.T) {
	t.Parallel()

	// Given an engine with G-1 waiting for its first run, told to stop starting
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "exit 0")
	f.engine.StopStarting()

	// When the engine runs
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has no run
	if d := detail(t, f.store); d.Run != nil {
		t.Errorf("G-1 has run %+v, want none", *d.Run)
	}
}

func TestStopStarting_StartsNoneOfTheRunsAPassUnderWayHadListed(t *testing.T) {
	t.Parallel()

	// Given an engine that is told to stop starting just as its pass has listed G-1 as waiting
	var f fixture
	f = newFixtureWithStore(t, "", "The save button has no label.", func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, listWaitingWorkItems: func(ctx context.Context) ([]factory.WorkItem, error) {
			items, err := s.ListWaitingWorkItems(ctx)
			f.engine.StopStarting()
			return items, err
		}}
	})
	fakeClaude(t, f.engine, "exit 0")

	// When the engine runs
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has no run
	if d := detail(t, f.store); d.Run != nil {
		t.Errorf("G-1 has run %+v, want none", *d.Run)
	}
}

func TestStopStarting_SendsNoneOfTheCleanupsAPassUnderWayHadListed(t *testing.T) {
	t.Parallel()

	// Given an engine that is told to stop starting just as its pass has listed a due prune
	var f fixture
	var store *sqlite.Store
	var actions atomic.Int32
	f = newFaultFixture(t, func(fs *faultStore) {
		store = fs.Store
		fs.dueCleanups = func(ctx context.Context, at time.Time) ([]factory.Cleanup, error) {
			due, err := fs.Store.DueCleanups(ctx, at)
			f.engine.StopStarting()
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

	// Then no action is sent
	if n := actions.Load(); n != 0 {
		t.Errorf("actions sent = %d, want 0", n)
	}
}

func TestStopStarting_KeepsTheCleanupsOfARunThatEndsAfterItStoredWithoutSendingThem(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder took, on an engine told to stop starting
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	wait := runInBackground(t, f.engine)
	jobID, req := takeTurn(t, f.engine)
	f.engine.StopStarting()

	// When the run ends
	finishTurn(t, f.engine, jobID, req)
	wait()

	// Then the release of its worktree is still stored, never tried
	due, err := f.store.DueCleanups(t.Context(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(due, func(c factory.Cleanup) bool { return c.Kind == factory.CleanupRelease }) {
		t.Errorf("stored clean-ups = %+v, want the run's %s", due, factory.CleanupRelease)
	}
}
