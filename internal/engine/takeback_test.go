package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

func TestTakeAction_GivesBackAnActionClaimedAsItsTakeEnded(t *testing.T) {
	t.Parallel()

	// Given an action of G-1 waiting for remote-1, which takes no action yet
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	if err := f.engine.Announce(t.Context(), "remote-1", runner.Announcement{Places: 1}); err != nil {
		t.Fatal(err)
	}
	runID := startRunOf(t, f, 1)
	go func() {
		_, _ = f.engine.Act(t.Context(), "G-1", runID, runner.ActionRequest{Kind: runner.ActionPrepareTmp, RunID: runID})
	}()
	waitFor(t, "the action's job", func() bool { return len(jobsOf(t, f, runID)) > 0 })

	// When remote-1 takes an action on a context that has ended
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, took, err := f.engine.TakeAction(ended, "remote-1")

	// Then that take gets nothing, the action is untaken, and remote-1's next take gets it
	if took || err != nil {
		t.Fatalf("take on an ended context = %t, %v; want nothing", took, err)
	}
	if jobs := jobsOf(t, f, runID); len(jobs) != 1 || jobs[0].Holder != "" {
		t.Fatalf("jobs = %+v, want one untaken", jobs)
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	jobID, _, took, err := f.engine.TakeAction(ctx, "remote-1")
	if !took || err != nil || jobID != jobsOf(t, f, runID)[0].ID {
		t.Errorf("next take = %d, %t, %v; want the action", jobID, took, err)
	}
}

func TestTakeJob_GivesBackAJobClaimedAsItsTakeEnded(t *testing.T) {
	t.Parallel()

	// Given G-1's turn job waiting for remote-1, which takes no job yet
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	fakeClaude(t, f.engine, "")
	announce(t, f.engine, "remote-1")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	waitFor(t, "G-1's turn job", func() bool { return len(turnJobsOf(t, f.store, 1)) > 0 })

	// When remote-1 takes a job on a context that has ended
	ended, end := context.WithCancel(ctx)
	end()
	_, _, took, err := f.engine.TakeJob(ended, "remote-1")

	// Then that take gets nothing, the job is untaken, and remote-1's next take gets it
	if took || err != nil {
		t.Fatalf("take on an ended context = %t, %v; want nothing", took, err)
	}
	if jobs := turnJobsOf(t, f.store, 1); len(jobs) != 1 || jobs[0].Holder != "" {
		t.Fatalf("jobs = %+v, want one untaken", jobs)
	}
	jobID, _, took, err := f.engine.TakeJob(ctx, "remote-1")
	if !took || err != nil || jobID != turnJobsOf(t, f.store, 1)[0].ID {
		t.Errorf("next take = %d, %t, %v; want the job", jobID, took, err)
	}
	if took {
		_, _, _, _ = f.engine.ReportJob(ctx, "remote-1", jobID, 1, nil, "",
			&runner.TurnEnd{StartFailure: "ended by the test"})
	}
	if err := <-ran; err != nil {
		t.Errorf("RunOnce: %v", err)
	}
}

// jobsOf are the jobs of run runID, oldest first.
func jobsOf(t *testing.T, f fixture, runID int64) []factory.Job {
	t.Helper()
	jobs, err := f.store.JobsOfRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}
