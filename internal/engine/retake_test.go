package engine_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// takenAction asks for an action of run runID and answers the job of
// the action once gate's runner took it.
func takenAction(t *testing.T, f fixture, gate *gatedActions, runID int64) factory.Job {
	t.Helper()
	go func() {
		_, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})
	}()
	receive(t, gate.taken, "action")
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Holder == "" {
		t.Fatalf("jobs = %+v, want one taken", jobs)
	}
	return jobs[0]
}

// holdAnswers holds gate's answers until release.
func holdAnswers(t *testing.T) (setUp func(*gatedActions), release func()) {
	held, release := releaser(t)
	return func(g *gatedActions) { g.hold = func(runner.ActionRequest) <-chan struct{} { return held } }, release
}

func TestRetakeAction_GivesTheActionAgainWithOnlyTheTimeLeftUntilItsDeadline(t *testing.T) {
	t.Parallel()

	// Given an action answered within a minute that a runner took and has not answered
	hold, release := holdAnswers(t)
	defer release()
	f, gate, runID := actFixture(t, time.Minute, hold)
	clock := &testClock{at: time.Now()}
	f.engine.Now = clock.now
	job := takenAction(t, f, gate, runID)

	// When 20 s later its runner takes it again
	clock.set(clock.now().Add(20 * time.Second))
	req, ok, err := f.engine.RetakeAction(t.Context(), job.Holder, job.ID)

	// Then it gets the action, limited to the time left until the stored deadline
	if !ok || err != nil || req.Kind != runner.ActionPrepareTmp {
		t.Fatalf("retake = %+v, %t, %v; want the action", req, ok, err)
	}
	if want := job.Deadline.Sub(clock.now()); req.TimeLimit != want {
		t.Errorf("time limit = %v, want %v", req.TimeLimit, want)
	}
}

func TestRetakeAction_RefusesAnActionWhoseDeadlinePassed(t *testing.T) {
	t.Parallel()

	// Given an action answered within a minute that a runner took and has not answered
	hold, release := holdAnswers(t)
	defer release()
	f, gate, runID := actFixture(t, time.Minute, hold)
	clock := &testClock{at: time.Now()}
	f.engine.Now = clock.now
	job := takenAction(t, f, gate, runID)

	// When its runner takes it again after its deadline
	clock.set(job.Deadline)
	_, ok, err := f.engine.RetakeAction(t.Context(), job.Holder, job.ID)

	// Then it gets nothing
	if ok || err != nil {
		t.Errorf("retake = %t, %v; want nothing", ok, err)
	}
}

// takenTurnJob starts G-1's run and answers the id of its turn's job once remote-1 took it, on an engine with a job
// lease of an hour on clock. The turn ends when the test does.
func takenTurnJob(t *testing.T, clock *testClock) (fixture, int64) {
	t.Helper()
	f, jobID, _ := takenTurnJobAt(t, clock, nil)
	return f, jobID
}

// takenTurnJobAt is takenTurnJob on a fixture set up by setUp when it is set, also answering a function that waits
// for the run to end and answers RunOnce's error.
func takenTurnJobAt(t *testing.T, clock *testClock, setUp func(fixture)) (fixture, int64, func() error) {
	t.Helper()
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	f.engine.JobLease = time.Hour
	f.engine.Now = clock.now
	if setUp != nil {
		setUp(f)
	}
	fakeClaude(t, f.engine, "")
	announce(t, f.engine, "remote-1")
	// t.Context ends before the clean-ups run, and the run is to end by its last report in one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	ranErr := sync.OnceValue(func() error { return <-ran })
	jobID, _, ok, err := f.engine.TakeJob(ctx, "remote-1")
	if err != nil || !ok {
		cancel()
		t.Fatalf("take = %t, %v; want a job", ok, err)
	}
	t.Cleanup(func() {
		defer cancel()
		_, _, _, _ = f.engine.ReportJob(ctx, "remote-1", jobID, 1, nil, "",
			&runner.TurnEnd{StartFailure: "ended by the test"})
		if err := ranErr(); err != nil {
			t.Errorf("RunOnce: %v", err)
		}
	})
	return f, jobID, ranErr
}

func TestRetakeJob_GivesTheJobAgainWithItsLeaseRenewed(t *testing.T) {
	t.Parallel()

	// Given G-1's turn job that remote-1 took, with a job lease of an hour
	clock := &testClock{at: time.Now()}
	f, jobID := takenTurnJob(t, clock)

	// When half an hour later remote-1 takes it again
	clock.set(clock.now().Add(30 * time.Minute))
	req, ok, err := f.engine.RetakeJob(t.Context(), "remote-1", jobID)

	// Then it gets G-1's turn, with its lease ending an hour from now
	if !ok || err != nil || req.Ref != "G-1" {
		t.Fatalf("retake = %+v, %t, %v; want G-1's turn", req, ok, err)
	}
	jobs := turnJobsOf(t, f.store, 1)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v, want one", jobs)
	}
	want := clock.now().Add(time.Hour)
	if want.Sub(jobs[0].LeaseUntil).Abs() >= time.Millisecond {
		t.Errorf("leased until %v, want %v", jobs[0].LeaseUntil, want)
	}
}

func TestRetakeJob_RefusesAJobWhoseLeasePassedOrThatAnotherRunnerHolds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		later  time.Duration
		holder string
	}{
		{name: "lease passed", later: 2 * time.Hour, holder: "remote-1"},
		{name: "other holder", later: 0, holder: "remote-2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's turn job that remote-1 took, with a job lease of an hour
			clock := &testClock{at: time.Now()}
			f, jobID := takenTurnJob(t, clock)

			// When the job is taken again later
			clock.set(clock.now().Add(c.later))
			_, ok, err := f.engine.RetakeJob(t.Context(), c.holder, jobID)

			// Then nothing is given
			if ok || err != nil {
				t.Errorf("retake = %t, %v; want nothing", ok, err)
			}
		})
	}
}

func TestRetakeJob_EndsACodexJobWhoseRunnerReannouncedCodexUnavailableAndFailsTheRunWithItsReason(t *testing.T) {
	t.Parallel()

	// Given G-1 at a codex station, whose turn job remote-1 took, then remote-1 announcing codex unavailable
	clock := &testClock{at: time.Now()}
	f, jobID, ranErr := takenTurnJobAt(t, clock, func(f fixture) { codexStation(f, "") })
	reason := "cannot start codex: not found"
	if err := f.engine.Announce(t.Context(), "remote-1", runner.Announcement{
		Places: 1, Unavailable: map[string]string{factory.ProviderCodex: reason},
	}); err != nil {
		t.Fatal(err)
	}

	// When remote-1 takes the job again while its lease lasts
	req, ok, err := f.engine.RetakeJob(t.Context(), "remote-1", jobID)

	// Then it gets nothing, and the run failed with remote-1's reason
	if ok || err != nil {
		t.Fatalf("retake = %+v, %t, %v; want nothing", req, ok, err)
	}
	if err := ranErr(); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if run := detail(t, f.store).Run; run == nil || run.Status != factory.RunFailed ||
		!strings.Contains(run.FailureReason, "runner remote-1 cannot run Codex: "+reason) {
		t.Errorf("run = %+v, want failed saying runner remote-1 cannot run Codex because %q", run, reason)
	}
}
