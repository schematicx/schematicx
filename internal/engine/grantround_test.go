package engine_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/workitem"
)

// buildLimitFixture is a fixture whose G-1 at build (max_visits 2) → review → build has had its second review run
// fail with "Build limit reached"; the claude after those four runs runs the scripts more.
func buildLimitFixture(t *testing.T, more ...string) fixture {
	t.Helper()
	f := newFixture(t, "")
	withStations(t, f, limitedBuild(to("review"), 2), station("review", to("build")))
	scriptedClaude(t, f.runner, append([]string{"finish_ok", "finish_ok", "finish_ok", "finish_ok"}, more...)...)
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return f
}

// grantedVisits is the visits to station granted past its limit as G-1's latest run counts them.
func grantedVisits(t *testing.T, f fixture, station string) int {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	_, granted, err := f.store.CountedVisits(t.Context(), runs[len(runs)-1].ID, station,
		workitem.StationTitle(station)+" limit reached")
	if err != nil {
		t.Fatalf("counted visits: %v", err)
	}
	return granted
}

func TestGrantReviewRound_LetsExactlyOneMoreVisitThroughAndTheNextFailsAtTheLimitAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 whose second review run failed with "Build limit reached" at build (max_visits 2) → review → build,
	// and agents that finish at every station after it
	f := buildLimitFixture(t, "finish_ok", "finish_ok", "finish_ok")

	// When granting G-1 a review round and running once
	station, err := f.runner.GrantReviewRound(t.Context(), "G", 1, "", nil)
	if err != nil {
		t.Fatalf("GrantReviewRound: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the grant was for build, the retried review went on to a third build, and the review after it failed at
	// Build's limit again rather than having a fresh allowance of two
	if station != "build" {
		t.Errorf("station = %q, want build", station)
	}
	want := []visit{
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "review"},
		{Station: "review", Number: 1, Status: factory.RunDone, Next: "build"},
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review"},
		{Station: "review", Number: 2, Status: factory.RunFailed},
		{Station: "review", Number: 2, Status: factory.RunDone, Next: "build"},
		{Station: "build", Number: 3, Status: factory.RunDone, Next: "review"},
		{Station: "review", Number: 3, Status: factory.RunFailed},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Run.FailureReason != "Build limit reached" {
		t.Errorf("latest run failed with %q, want Build limit reached", d.Run.FailureReason)
	}
}

func TestGrantReviewRound_RefusesAWorkItemThatFailedForAnotherReasonAndGrantsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 at build (max_visits 2) → review → build whose first run failed because claude exited 1
	f := newFixture(t, "")
	withStations(t, f, limitedBuild(to("review"), 2), station("review", to("build")))
	scriptedClaude(t, f.runner, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When granting G-1 a review round
	_, err := f.runner.GrantReviewRound(t.Context(), "G", 1, "", nil)

	// Then it is refused as not at a limit, G-1's run stays failed, and build has no granted visit
	var notAtLimit *engine.NotAtLimitError
	if !errors.As(err, &notAtLimit) {
		t.Fatalf("err = %v, want a *engine.NotAtLimitError", err)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed {
		t.Errorf("latest run %+v, want still failed", d.Run)
	}
	if granted := grantedVisits(t, f, "build"); granted != 0 {
		t.Errorf("granted = %d, want 0", granted)
	}
}

func TestGrantReviewRound_RefusesAWorkItemWhoseLatestRunIsQueuedAndGrantsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review run failed at Build's limit and was retried, so its latest run is queued
	f := buildLimitFixture(t)
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When granting G-1 a review round
	_, err := f.runner.GrantReviewRound(t.Context(), "G", 1, "", nil)

	// Then it is refused saying its latest run is queued, and build has no granted visit
	var notAtLimit *engine.NotAtLimitError
	if !errors.As(err, &notAtLimit) || notAtLimit.Why != "its latest run is queued" {
		t.Fatalf("err = %v, want a *engine.NotAtLimitError saying its latest run is queued", err)
	}
	if granted := grantedVisits(t, f, "build"); granted != 0 {
		t.Errorf("granted = %d, want 0", granted)
	}
}

func TestGrantReviewRound_RefusesAStationOtherThanTheOneWhoseLimitFailedTheRun(t *testing.T) {
	t.Parallel()

	// Given G-1 whose review run failed with "Build limit reached"
	f := buildLimitFixture(t)

	// When granting G-1 a review round at review
	_, err := f.runner.GrantReviewRound(t.Context(), "G", 1, "review", nil)

	// Then it is refused naming build, G-1's run stays failed, and build has no granted visit
	var notAtLimit *engine.NotAtLimitError
	if !errors.As(err, &notAtLimit) {
		t.Fatalf("err = %v, want a *engine.NotAtLimitError", err)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed {
		t.Errorf("latest run %+v, want still failed", d.Run)
	}
	if granted := grantedVisits(t, f, "build"); granted != 0 {
		t.Errorf("granted = %d, want 0", granted)
	}
}
