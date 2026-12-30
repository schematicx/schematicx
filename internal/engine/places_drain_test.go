package engine_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// draining are Jobs whose runners announce themselves draining.
type draining struct {
	runner.Jobs
}

func (d draining) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	a.Draining = true
	return d.Jobs.Announce(ctx, holder, a)
}

func TestRunOnce_LeavesAWaitingRunWaitingWhileItsOnlyRunnerDrainsAndStartsItOnceItAnnouncesWithoutDraining(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 waiting, a claude that succeeds, and the only runner, local, announcing itself draining
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	fakeClaude(t, f.engine, "")
	runJobsThrough(t, f.engine, 1, draining{f.engine})

	// When the engine runs for a while
	waiting, stopWaiting := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stopWaiting()
	waitErr := f.engine.RunOnce(waiting)

	// Then no run started
	if !errors.Is(waitErr, context.DeadlineExceeded) {
		t.Errorf("RunOnce while draining = %v, want it waiting until its context ended", waitErr)
	}
	if run := detail(t, f.store).Run; run != nil {
		t.Fatalf("run = %+v, want none while the only runner drains", run)
	}

	// When local announces itself again without draining, and the engine runs once
	if err := f.engine.Announce(t.Context(), runner.DefaultHolder, runner.Announcement{Places: 1}); err != nil {
		t.Fatalf("announce local: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := f.engine.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1's run is done
	if run := detail(t, f.store).Run; run == nil || run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", run)
	}
}

func TestRunOnce_GivesARunHoldingADrainingRunnersPlaceItsTurnAndActionsThereUntilItEndsAndFreesThePlace(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 waiting, a claude that succeeds, the only runner, local, of 1 place, and local announcing itself
	// draining once G-1's run holds its place, just before its turn's job is stored
	var f fixture
	var heldWhileDraining atomic.Int64
	heldWhileDraining.Store(-1)
	f = newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, createJob: func(ctx context.Context, runID int64, request []byte, at time.Time) (
			int64, error,
		) {
			if heldWhileDraining.Load() < 0 {
				if err := f.engine.Announce(ctx, runner.DefaultHolder, runner.Announcement{
					Places: 1, Draining: true,
				}); err != nil {
					return 0, err
				}
				held, err := f.engine.HeldPlaces(ctx, runner.DefaultHolder)
				if err != nil {
					return 0, err
				}
				heldWhileDraining.Store(int64(held))
			}
			return s.CreateJob(ctx, runID, request, at)
		}}
	})
	fakeClaude(t, f.engine, "")
	runJobs(t, f.engine, 1)

	// When the engine runs until G-1's run ended and no place on local is held any more
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	waitFor(t, "G-1's run to end and free its place", func() bool {
		run := detail(t, f.store).Run
		held, err := f.engine.HeldPlaces(t.Context(), runner.DefaultHolder)
		return err == nil && held == 0 && run != nil && run.Status != factory.RunRunning
	})
	cancel()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then local read 1 place held as it began draining, and G-1's run is done with its turn and later actions
	// taken by local
	if held := heldWhileDraining.Load(); held != 1 {
		t.Errorf("places held on local as it began draining = %d, want 1", held)
	}
	run := detail(t, f.store).Run
	if run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", run)
	}
	jobs, err := f.store.JobsOfRun(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var turnID int64
	actionsAfter := 0
	for _, j := range jobs {
		switch {
		case j.Kind == factory.JobTurn && turnID == 0:
			turnID = j.ID
			if j.Holder != runner.DefaultHolder {
				t.Errorf("turn job held by %q, want local", j.Holder)
			}
		case j.Kind == factory.JobAction && turnID != 0:
			actionsAfter++
			if j.Holder != runner.DefaultHolder {
				t.Errorf("action job %d held by %q, want local", j.ID, j.Holder)
			}
		}
	}
	if turnID == 0 || actionsAfter == 0 {
		t.Errorf("jobs = %+v, want a turn and actions after it", jobs)
	}
}

func TestRunOnce_CountsThePlaceOfARunBeingAdmittedWhenItsRunnerBeginsDraining(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting, a claude that succeeds, the only runner, local, of 1 place, and local announcing itself
	// draining while G-1's run is being admitted, before the run is stored
	var f fixture
	var heldWhileDraining atomic.Int64
	heldWhileDraining.Store(-1)
	f = newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), func(s *sqlite.Store) engine.Store {
		return &faultStore{Store: s, queuedResume: func(ctx context.Context, letter string, number int) (
			factory.QueuedResume, error,
		) {
			if heldWhileDraining.Load() < 0 {
				if err := f.engine.Announce(ctx, runner.DefaultHolder, runner.Announcement{
					Places: 1, Draining: true,
				}); err != nil {
					return factory.QueuedResume{}, err
				}
				held, err := f.engine.HeldPlaces(ctx, runner.DefaultHolder)
				if err != nil {
					return factory.QueuedResume{}, err
				}
				heldWhileDraining.Store(int64(held))
			}
			return s.QueuedResume(ctx, letter, number)
		}}
	})
	fakeClaude(t, f.engine, "")
	runJobs(t, f.engine, 1)

	// When the engine runs until G-1's run ended
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	waitFor(t, "G-1's run to end", func() bool {
		run := detail(t, f.store).Run
		return run != nil && run.Status != factory.RunRunning
	})
	cancel()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then local read the run's place held as it began draining, and the run is done
	if held := heldWhileDraining.Load(); held != 1 {
		t.Errorf("places held on local as it began draining = %d, want 1", held)
	}
	if run := detail(t, f.store).Run; run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", run)
	}
}

// lateFirstAnnouncement are Jobs at an engine that takes the first announcement only after its sender gave up on it:
// it keeps the announcement, answers when ctx ends, and leaves it to the test to apply.
type lateFirstAnnouncement struct {
	runner.Jobs
	first      chan runner.Announcement
	announcing chan struct{}
	once       sync.Once
}

func (l *lateFirstAnnouncement) Announce(ctx context.Context, holder string, a runner.Announcement) error {
	first := false
	l.once.Do(func() { first = true })
	if !first {
		return l.Jobs.Announce(ctx, holder, a)
	}
	close(l.announcing)
	<-ctx.Done()
	l.first <- a
	return ctx.Err()
}

func TestAnnounce_LeavesAWaitingRunWaitingWhenARunnersFirstAnnouncementArrivesAfterItsDrain(t *testing.T) {
	t.Parallel()

	// Given G-1 waiting, and the only runner stopped while the engine had not yet taken its first announcement
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	jobs := &lateFirstAnnouncement{
		Jobs: f.engine, first: make(chan runner.Announcement, 1), announcing: make(chan struct{}),
	}
	drain := make(chan struct{})
	work := workOf(t, f.engine)
	work.ClaudeCommand = os.Args[0] // Any program that exists: no run may start.
	local := &runner.Local{Jobs: jobs, Work: work, Drain: drain, DrainPoll: 5 * time.Millisecond}
	returned := make(chan error, 1)
	go func() { returned <- local.Run(t.Context()) }()
	<-jobs.announcing
	close(drain)
	if err := <-returned; err != nil {
		t.Fatalf("Run: %v", err)
	}

	// When the engine takes the first announcement now, and runs for a while
	if err := f.engine.Announce(t.Context(), runner.DefaultHolder, <-jobs.first); err != nil {
		t.Fatalf("announce the first announcement late: %v", err)
	}
	waiting, stopWaiting := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stopWaiting()
	waitErr := f.engine.RunOnce(waiting)

	// Then no run started
	if !errors.Is(waitErr, context.DeadlineExceeded) {
		t.Errorf("RunOnce = %v, want it waiting until its context ended", waitErr)
	}
	if run := detail(t, f.store).Run; run != nil {
		t.Errorf("run = %+v, want none on a runner that has exited", run)
	}
}
