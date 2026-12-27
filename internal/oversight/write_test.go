package oversight_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// cancellingRunner retries by cancelling the caller's context, as a client that disconnects mid-retry, and fails the
// retry when its own context was cancelled by that.
type cancellingRunner struct {
	oversight.Runner
	cancel context.CancelFunc
}

func (r cancellingRunner) Retry(ctx context.Context, _ string, _ int, _ string, _ *workitem.HistoryEntry) error {
	r.cancel()
	return ctx.Err()
}

func TestWriteTool_RunsItsActionToTheEndWhenTheCallerGoesAway(t *testing.T) {
	// Given a retry during which the caller's context is cancelled
	callCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tools := oversight.New(listed{}, definition.Fixed(factory.Definition{}), nil, cancellingRunner{cancel: cancel},
		time.Now).For("My laptop", []string{"retry"})

	// When retry is called
	result, err := tools.Call(callCtx, "retry", json.RawMessage(`{"ref":"G-1","reason":"PR #307 is merged"}`))

	// Then the retry ran with a context the caller's going away did not cancel
	if err != nil || result.IsError {
		t.Errorf("retry = %+v, %v; want it done", result, err)
	}
}

// pauseTools is the pause and resume tools over runner, given to the connection ops, with the clock at.
func pauseTools(runner *run.Runner, at time.Time) oversight.ToolSet {
	return oversight.New(listed{}, definition.Fixed(factory.Definition{}), nil, runner, func() time.Time { return at }).
		For("ops", []string{"pause", "resume"})
}

func TestPauseTool_PausesTheFactoryAndAnswersSinceAndReason(t *testing.T) {
	// Given a runner that is not paused
	runner := storedRunner(t)
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

	// When pause is called by ops
	result, err := pauseTools(runner, at).Call(t.Context(), "pause", json.RawMessage(`{"reason":"updating"}`))

	// Then it answers paused since then for the reason, and the runner holds that pause
	want := `{"paused":true,"reason":"updating","since":"2026-12-24T09:00:00Z"}`
	if err != nil || result.IsError || result.Text != want {
		t.Errorf("pause = %+v, %v; want %s", result, err, want)
	}
	got, paused := runner.Paused()
	if diff := cmp.Diff(run.Pause{Since: at, Connection: "ops", Reason: "updating"}, got); !paused || diff != "" {
		t.Errorf("pause (paused %v) (-want +got):\n%s", paused, diff)
	}
}

func TestPauseTool_RefusesAPausedFactoryAndKeepsItsPause(t *testing.T) {
	// Given a runner paused by ops for updating
	runner := storedRunner(t)
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	if err := runner.Pause(t.Context(), at, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When pause is called again an hour later
	result, err := pauseTools(runner, at.Add(time.Hour)).Call(t.Context(), "pause",
		json.RawMessage(`{"reason":"again"}`))

	// Then it answers a tool error naming the pause, which stays as it was
	want := "The factory is already paused since 2026-12-24T09:00:00Z by ops: updating."
	if err != nil || !result.IsError || result.Text != want {
		t.Errorf("pause = %+v, %v; want the error %q", result, err, want)
	}
	got, paused := runner.Paused()
	if diff := cmp.Diff(run.Pause{Since: at, Connection: "ops", Reason: "updating"}, got); !paused || diff != "" {
		t.Errorf("pause (paused %v) (-want +got):\n%s", paused, diff)
	}
}

func TestResumeTool_RefusesAFactoryThatIsNotPaused(t *testing.T) {
	// Given a runner that is not paused
	runner := storedRunner(t)

	// When resume is called
	result, err := pauseTools(runner, time.Now()).Call(t.Context(), "resume", json.RawMessage(`{"reason":"done"}`))

	// Then it answers a tool error and the runner stays not paused
	if err != nil || !result.IsError || result.Text != "The factory is not paused." {
		t.Errorf("resume = %+v, %v; want the error that the factory is not paused", result, err)
	}
	if _, paused := runner.Paused(); paused {
		t.Error("the runner is paused, want not paused")
	}
}

func TestResumeTool_EndsThePause(t *testing.T) {
	// Given a runner paused by ops
	runner := storedRunner(t)
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	if err := runner.Pause(t.Context(), at, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When resume is called
	result, err := pauseTools(runner, at.Add(time.Hour)).Call(t.Context(), "resume",
		json.RawMessage(`{"reason":"updated"}`))

	// Then it answers not paused and the runner is no longer paused
	want := `{"paused":false,"reason":"updated","since":"2026-12-24T09:00:00Z"}`
	if err != nil || result.IsError || result.Text != want {
		t.Errorf("resume = %+v, %v; want %s", result, err, want)
	}
	if _, paused := runner.Paused(); paused {
		t.Error("the runner is paused, want not paused")
	}
}

func TestPauseTool_RefusesACallWithoutAReason(t *testing.T) {
	// Given a runner that is not paused
	runner := storedRunner(t)

	// When pause is called without a reason
	result, err := pauseTools(runner, time.Now()).Call(t.Context(), "pause", json.RawMessage(`{}`))

	// Then it answers a tool error and the runner stays not paused
	if err != nil || !result.IsError {
		t.Errorf("pause = %+v, %v; want a tool error", result, err)
	}
	if _, paused := runner.Paused(); paused {
		t.Error("the runner is paused, want not paused")
	}
}
