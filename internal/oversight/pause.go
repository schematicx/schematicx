package oversight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

const pauseDescription = "Pause the factory: agents already running finish, with the agents they spawn, but no " +
	"queued run starts until resume. A restart ends the pause. Answers since when and why it is paused."

const resumeDescription = "Resume a paused factory: the work held by the pause starts at once."

var pauseSchema = json.RawMessage(`{"type":"object","properties":{` + reasonSchema +
	`},"required":["reason"],"additionalProperties":false}`)

func callPause(ctx context.Context, o *Oversight, _ string, history *workitem.HistoryEntry,
	args json.RawMessage,
) (run.ToolResult, error) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("pause takes reason as a string: %v", err), nil
	}
	err := o.runner.Pause(ctx, history.At, history.Connection, history.Reason)
	if errors.Is(err, run.ErrAlreadyPaused) {
		if p, ok := o.runner.Paused(); ok {
			return toolError("The factory is already paused since %s by %s: %s.", p.Since.UTC().Format(time.RFC3339),
				p.Connection, p.Reason), nil
		}
		return toolError("The factory is already paused."), nil
	}
	if err != nil {
		return run.ToolResult{}, fmt.Errorf("pause: %w", err)
	}
	return answer("pause", map[string]any{
		"paused": true, "since": history.At.UTC().Format(time.RFC3339), "reason": history.Reason,
	})
}

func callResume(ctx context.Context, o *Oversight, _ string, history *workitem.HistoryEntry,
	args json.RawMessage,
) (run.ToolResult, error) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("resume takes reason as a string: %v", err), nil
	}
	p, _ := o.runner.Paused()
	err := o.runner.Resume(ctx, history.At, history.Connection, history.Reason)
	if errors.Is(err, run.ErrNotPaused) {
		return toolError("The factory is not paused."), nil
	}
	if err != nil {
		return run.ToolResult{}, fmt.Errorf("resume: %w", err)
	}
	return answer("resume", map[string]any{
		"paused": false, "since": p.Since.UTC().Format(time.RFC3339), "reason": history.Reason,
	})
}
