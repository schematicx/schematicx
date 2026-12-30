package engine_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

// grantAcrossRestart grants run runID PR #12 with comment_pr at f's gateway until an hour from now, and restarts the
// gateway over its grants.
func grantAcrossRestart(t *testing.T, f fixture, runID int64) {
	t.Helper()
	grant := factory.RunGrant{
		RunID: runID, Repo: "Acme/Widgets", PR: 12, Tools: []string{"comment_pr"}, Until: time.Now().Add(time.Hour),
	}
	if err := f.engine.Remote.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	f.gateway.restart(t)
}

func TestRecover_EndsTheGrantOfARunningRunThatTheGatewayKeptAcrossTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1 with a run left running whose grant the restarted gateway kept
	f := newFixture(t, "")
	startRunningRun(t, f)
	runID := detail(t, f.store).Run.ID
	grantAcrossRestart(t, f, runID)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(runID, f.gateway.RunAPIAuthorization(runID)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_EndsTheGrantOfARunningSpawnThatTheGatewayKeptAcrossTheRestart(t *testing.T) {
	t.Parallel()

	// Given G-1 at build waiting on a review left running, whose grant the restarted gateway kept
	f := newFixture(t, "")
	withSpawns(t, f)
	review := spawnerWaitingOn(t, f, true)
	grantAcrossRestart(t, f, review)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the review's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(review, f.gateway.RunAPIAuthorization(review)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_EndsAGrantTheGatewayKeptForARunThatIsNoLongerRunning(t *testing.T) {
	t.Parallel()

	// Given a run that is not running, whose grant the restarted gateway kept as its end could not be kept before
	f := newFixture(t, "")
	const ended = 99
	grantAcrossRestart(t, f, ended)

	// When the engine recovers
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(ended, f.gateway.RunAPIAuthorization(ended)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

// failingEndAll is a Remote whose first fails calls of EndAllRuns fail without reaching the gateway; it counts every
// call.
type failingEndAll struct {
	engine.Remote
	fails int64
	calls *atomic.Int64
}

func (f failingEndAll) EndAllRuns(ctx context.Context) error {
	if f.calls.Add(1) <= f.fails {
		return errors.New("the gateway answered: the gateway is closing")
	}
	return f.Remote.EndAllRuns(ctx)
}

func TestRecover_EndsEveryGrantAgainOnTheNextPassWhenItFailedAndThenNoMore(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway whose first end of every grant fails
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	calls := &atomic.Int64{}
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 1, calls: calls}

	// When the engine recovers and runs once, through several passes
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every grant was ended once more, which worked, and not again after it, so G-1's run kept its grant
	if got := calls.Load(); got != 2 {
		t.Errorf("EndAllRuns calls = %d, want 2", got)
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_LeavesAWorkItemWaitingWhileEndingEveryGrantAgainStillFails(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway whose end of every grant fails ten times
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 10, calls: &atomic.Int64{}}

	// When the engine recovers and runs once, while ending every grant fails again
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has no run yet, so it starts once ending every grant works
	if d := detail(t, f.store); d.Run != nil {
		t.Errorf("run = %+v, want none", d.Run)
	}
}

func TestRecover_RefusesAnEarlierRunsKeyOnceEndingEveryGrantAgainWorked(t *testing.T) {
	t.Parallel()

	// Given a run of an earlier process whose grant the restarted gateway kept, and a gateway whose first end of every
	// grant fails
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	const ended = 99
	grantAcrossRestart(t, f, ended)
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, fails: 1, calls: &atomic.Int64{}}

	// When the engine recovers and runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the earlier run's key is refused at the gateway
	err := f.gateway.engineClient().ForRun(ended, f.gateway.RunAPIAuthorization(ended)).
		CreateComment(t.Context(), "acme/widgets", 12, "late")
	var refused *gateway.NotGrantedError
	if !errors.As(err, &refused) {
		t.Errorf("err = %v, want a *gateway.NotGrantedError", err)
	}
}

func TestRecover_DoesNotEndEveryGrantAgainWhenItWorked(t *testing.T) {
	t.Parallel()

	// Given G-1, a claude that finishes, and a gateway that ends every grant
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	calls := &atomic.Int64{}
	f.engine.Remote = failingEndAll{Remote: f.engine.Remote, calls: calls}

	// When the engine recovers and runs once
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then every grant was ended only at Recover
	if got := calls.Load(); got != 1 {
		t.Errorf("EndAllRuns calls = %d, want 1", got)
	}
}
