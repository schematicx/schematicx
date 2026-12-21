package oversight_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/oversight"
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
	tools := oversight.New(listed{}, definition.Fixed(definition.Definition{}), nil, cancellingRunner{cancel: cancel},
		time.Now).For("My laptop", []string{"retry"})

	// When retry is called
	result, err := tools.Call(callCtx, "retry", json.RawMessage(`{"ref":"G-1","reason":"PR #307 is merged"}`))

	// Then the retry ran with a context the caller's going away did not cancel
	if err != nil || result.IsError {
		t.Errorf("retry = %+v, %v; want it done", result, err)
	}
}
