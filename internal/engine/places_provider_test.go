package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

func TestTakeJob_GivesACodexRunsJobOnlyToARunnerThatCanRunCodex(t *testing.T) {
	t.Parallel()

	// Given G-1 at a codex station, a job lease of 100 ms on the real clock, a runner a-no-codex of 2 places that
	// announced codex unavailable and a runner b-codex of 1 place, and G-1's run started with its turn's job stored
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	codexStation(f, "")
	f.engine.JobLease = 100 * time.Millisecond
	f.engine.Now = time.Now
	announceAs(t, f.engine, "a-no-codex", runner.Announcement{
		Places: 2, Unavailable: map[string]string{factory.ProviderCodex: "cannot start codex: not found"},
	})
	announce(t, f.engine, "b-codex")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	select {
	case <-created:
	case err := <-ran:
		t.Fatalf("RunOnce ended with %v before G-1's turn job was stored; run = %+v", err, detail(t, f.store).Run)
	}

	// When a-no-codex asks for a job without waiting for one, and then b-codex asks for one
	stopped, stop := context.WithCancel(t.Context())
	stop()
	_, _, noCodexGot, noCodexErr := f.engine.TakeJob(stopped, "a-no-codex")
	waiting, stopWaiting := context.WithTimeout(t.Context(), 10*time.Second)
	defer stopWaiting()
	jobID, req, got, err := f.engine.TakeJob(waiting, "b-codex")

	// Then a-no-codex gets none, and b-codex gets G-1's codex turn
	if noCodexGot || noCodexErr != nil {
		t.Errorf("a-no-codex's take = %t, %v; want no job", noCodexGot, noCodexErr)
	}
	if !got || err != nil || req.Ref != "G-1" || req.Provider != factory.ProviderCodex {
		t.Errorf("b-codex's take = job %d of %q on %q, %t, %v; want G-1's codex job", jobID, req.Ref, req.Provider, got,
			err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func TestRunOnce_FailsACodexRunWithoutAJobWhenNoAnnouncedRunnerCanRunCodex(t *testing.T) {
	t.Parallel()

	// Given G-1 at a codex station and the only runner announcing codex unavailable
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	codexStation(f, "")
	reason := "cannot start codex: not found"
	announceAs(t, f.engine, "remote-1", runner.Announcement{
		Places: 1, Unavailable: map[string]string{factory.ProviderCodex: reason},
	})

	// When the engine runs once; a run that started would wait for a turn no runner takes
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := f.engine.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed saying no runner can run Codex and why remote-1 cannot, and no turn job was made for it
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed ||
		!strings.Contains(d.Run.FailureReason, "no runner can run Codex") ||
		!strings.Contains(d.Run.FailureReason, reason) {
		t.Fatalf("run = %+v, want failed saying no runner can run Codex and %q", d.Run, reason)
	}
	if turns := turnJobsOf(t, f.store, d.Run.ID); len(turns) != 0 {
		t.Errorf("turn jobs = %+v, want none", turns)
	}
}

func TestTakeJob_EndsACodexJobInsteadOfGivingItWhenItsRunnerReannouncedCodexUnavailable(t *testing.T) {
	t.Parallel()

	// Given G-1 at a codex station, a job lease of 100 ms on the real clock, the only runner, a, able to run codex
	// when G-1's run started and its turn's job was stored, and a announcing codex unavailable after that
	created := make(chan struct{})
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			defer close(created)
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	codexStation(f, "")
	f.engine.JobLease = 100 * time.Millisecond
	f.engine.Now = time.Now
	announce(t, f.engine, "a")
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	select {
	case <-created:
	case err := <-ran:
		t.Fatalf("RunOnce ended with %v before G-1's turn job was stored; run = %+v", err, detail(t, f.store).Run)
	}
	reason := "cannot start codex: not found"
	announceAs(t, f.engine, "a", runner.Announcement{
		Places: 1, Unavailable: map[string]string{factory.ProviderCodex: reason},
	})

	// When a asks for a job, waiting a short while for one
	waiting, stopWaiting := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stopWaiting()
	jobID, req, got, err := f.engine.TakeJob(waiting, "a")

	// Then a gets no job, and the run failed with a's reason
	if got || err != nil {
		t.Errorf("a's take = job %d on %q, %t, %v; want no job", jobID, req.Provider, got, err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if run := detail(t, f.store).Run; run == nil || run.Status != factory.RunFailed ||
		!strings.Contains(run.FailureReason, "runner a cannot run Codex: "+reason) {
		t.Errorf("run = %+v, want failed saying runner a cannot run Codex because %q", run, reason)
	}
}

func TestRun_FailsACodexRunAtOnceWhileTheOnlyRunnerThatCannotRunCodexIsBusy(t *testing.T) {
	t.Parallel()

	// Given the only runner, of 1 place, announcing codex unavailable, G-1's run at implement holding that place with
	// a turn no one takes, and G-2 waiting at a codex station
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	fac := &f.engine.Definition.Current().Factories[0]
	review := fac.Stations[0]
	review.Name, review.StartsOn = "review", factory.StartsOn{}
	review.Provider, review.Tools, review.Model = factory.ProviderCodex, []factory.Tool{{Name: "Read"}}, ""
	fac.Stations = append(fac.Stations, review)
	fac.Model = ""
	reason := "cannot start codex: not found"
	announceAs(t, f.engine, "remote-1", runner.Announcement{
		Places: 1, Unavailable: map[string]string{factory.ProviderCodex: reason},
	})
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	ran := make(chan struct{})
	defer func() {
		stop()
		<-ran
	}()
	go func() {
		defer close(ran)
		f.engine.Run(ctx)
	}()
	waitFor(t, "G-1's turn job", func() bool {
		run := detail(t, f.store).Run
		return run != nil && len(turnJobsOf(t, f.store, run.ID)) == 1
	})

	// When G-2 comes to wait at the codex station
	insertWaiting(t, f, "review")
	f.engine.Wake()

	// Then G-2's run fails saying no runner can run Codex, while G-1's run still holds the place
	var run *factory.Run
	waitFor(t, "G-2's run to end", func() bool {
		d, err := f.store.WorkItemDetail(t.Context(), "G", 2)
		if err != nil {
			t.Fatal(err)
		}
		run = d.Run
		return run != nil && run.Status != factory.RunRunning
	})
	if run.Status != factory.RunFailed || !strings.Contains(run.FailureReason, "no runner can run Codex") {
		t.Errorf("G-2's run = %+v, want failed saying no runner can run Codex", run)
	}
}
