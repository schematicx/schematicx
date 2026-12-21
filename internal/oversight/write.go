package oversight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

// writeCall runs a write tool and, only when its action happened, returns the change to record in the work item's
// history; a refused call answers an error result and no change.
type writeCall func(ctx context.Context, o *Oversight, args json.RawMessage) (run.ToolResult, *change, error)

// change is what a write tool did to one work item.
type change struct {
	letter string
	number int
	action string
	// detail is the action's own facts, marshalled as a JSON object.
	detail any
}

const reasonSchema = `"reason":{"type":"string","minLength":1,"description":"Why, in a sentence; the work item's ` +
	`history keeps it with this connection's name."}`

const retryDescription = "Run a failed work item again by its ref: its station's agent starts a new run. Only a " +
	"work item whose latest run failed can be retried. The issue's title and body are reread from GitHub first. note, " +
	"when given, is handed to the agent in its prompt. reason is kept in the work item's history."

var retrySchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` +
	`"note":{"type":"string","description":"A note for the agent of the new run."},` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

const refreshIssueDescription = "Reread a work item's issue title and body from GitHub by its ref and keep them for " +
	"its next run, without starting one; answers whether they changed. reason is kept in the work item's history."

var refreshIssueSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

// callWrite refuses a call without a reason, runs the write tool t and records what it did with the connection's name.
func (s ToolSet) callWrite(ctx context.Context, t Tool, args json.RawMessage) (run.ToolResult, error) {
	var in struct {
		Reason string `json:"reason"`
	}
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &in); err != nil {
			return toolError("%s takes its arguments as an object with reason as a string: %v", t.Name, err), nil
		}
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return toolError("%s needs a reason: say in a sentence why, for the work item's history.", t.Name), nil
	}
	result, c, err := t.write(ctx, s.oversight, args)
	if err != nil || c == nil {
		return result, err
	}
	detail, err := json.Marshal(c.detail)
	if err != nil {
		return run.ToolResult{}, fmt.Errorf("%s: detail: %w", t.Name, err)
	}
	h := workitem.HistoryEntry{
		At: s.oversight.now(), Connection: s.connection, Action: c.action, Reason: reason, Detail: detail,
	}
	if err := s.oversight.workItems.AddWorkItemHistory(ctx, c.letter, c.number, h); err != nil {
		return run.ToolResult{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	return result, nil
}

func callRetry(ctx context.Context, o *Oversight, args json.RawMessage) (run.ToolResult, *change, error) {
	var in struct {
		Ref    string `json:"ref"`
		Note   string `json:"note"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("retry takes ref, note and reason as strings: %v", err), nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("retry: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	note := strings.TrimSpace(in.Note)
	err := o.runner.Retry(ctx, letter, number, note)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil, nil
	case errors.Is(err, run.ErrNotRetryable):
		why, err := o.notRetryableWhy(ctx, letter, number)
		if err != nil {
			return run.ToolResult{}, nil, fmt.Errorf("retry %s: %w", ref, err)
		}
		return toolError("%s cannot be retried: %s; only a work item whose latest run failed can be.", ref, why), nil,
			nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("retry %s: %w", ref, err)
	}
	result, err := answer("retry", map[string]any{"ref": ref, "status": string(run.Queued)})
	detail := struct {
		Note string `json:"note,omitempty"`
	}{Note: note}
	return result, &change{letter: letter, number: number, action: workitem.ActionRetried, detail: detail}, err
}

// notRetryableWhy says what the work item's latest main-line run is doing, or that it has none.
func (o *Oversight) notRetryableWhy(ctx context.Context, letter string, number int) (string, error) {
	runs, err := o.workItems.Runs(ctx, letter, number)
	if err != nil {
		return "", err
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].SpawnedBy == nil {
			return "its latest run is " + string(runs[i].Status), nil
		}
	}
	return "it has no run yet", nil
}

func callRefreshIssue(ctx context.Context, o *Oversight, args json.RawMessage) (run.ToolResult, *change, error) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("refresh_issue takes ref and reason as strings: %v", err), nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("refresh_issue: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	changed, err := o.runner.RefreshIssue(ctx, letter, number)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil, nil
	case errors.Is(err, run.ErrNoIssue):
		return toolError("%s has no GitHub issue to reread.", ref), nil, nil
	case errors.Is(err, run.ErrIssueUnreadable):
		return toolError("%s: %v", ref, err), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("refresh issue of %s: %w", ref, err)
	}
	result, err := answer("refresh issue", map[string]any{"ref": ref, "changed": changed})
	detail := struct {
		Changed bool `json:"changed"`
	}{Changed: changed}
	return result, &change{letter: letter, number: number, action: workitem.ActionRefreshedIssue, detail: detail}, err
}
