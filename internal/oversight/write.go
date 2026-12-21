package oversight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

// writeCall runs a write tool and, only when its action happened, returns the change to record in the work item's
// history; a refused call answers an error result and no change.
// connection is the calling connection's name.
type writeCall func(ctx context.Context, o *Oversight, connection string, args json.RawMessage) (run.ToolResult, *change,
	error)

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
	// A write that has begun runs to its end and into history even when the caller goes away, so no change is left
	// unrecorded.
	ctx = context.WithoutCancel(ctx)
	result, c, err := t.write(ctx, s.oversight, s.connection, args)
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

func callRetry(ctx context.Context, o *Oversight, _ string, args json.RawMessage) (run.ToolResult, *change, error) {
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

func callRefreshIssue(ctx context.Context, o *Oversight, _ string, args json.RawMessage) (run.ToolResult, *change, error) {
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

// maxReplyRunes is the longest reply, as for the UI's reply.
const maxReplyRunes = 20_000

const replyDescription = "Answer an agent that waits for the person, by its work item's ref, station and number, as " +
	"the UI's reply does: text goes to the agent as the person's reply and its run resumes. Only an agent whose " +
	"latest run waits on a question can be answered. reason is kept in the work item's history."

var replySchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` +
	`"station":{"type":"string"},"number":{"type":"integer","minimum":1,"description":"The agent's number at the ` +
	`station."},"text":{"type":"string","minLength":1,"maxLength":20000,"description":"The reply to the agent."},` +
	reasonSchema + `},"required":["ref","station","number","text","reason"],"additionalProperties":false}`)

const stopRunDescription = "Stop a running run by its work item's ref: its agent's processes are killed, the run " +
	"ends as failed with this connection's name and reason, its worktree is removed, and it can be retried. station " +
	"and number name a spawned agent; without them the work item's own run is stopped. reason is kept in the work " +
	"item's history."

var stopRunSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` +
	`"station":{"type":"string"},"number":{"type":"integer","minimum":1,"description":"The agent's number at the ` +
	`station."},` + reasonSchema + `},"required":["ref","reason"],"additionalProperties":false}`)

func callReply(ctx context.Context, o *Oversight, _ string, args json.RawMessage) (run.ToolResult, *change, error) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Number  int    `json:"number"`
		Text    string `json:"text"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("reply takes ref, station, text and reason as strings and number as an integer: %v", err),
			nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("reply: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	if in.Station == "" || in.Number <= 0 {
		return toolError("reply needs a station and an agent number of 1 or more."), nil, nil
	}
	if strings.TrimSpace(in.Text) == "" || utf8.RuneCountInString(in.Text) > maxReplyRunes {
		return toolError("reply needs a text of 1 to 20,000 characters."), nil, nil
	}
	err := o.runner.Reply(ctx, letter, number, in.Station, in.Number, in.Text)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no agent %s %d of work item %s.", in.Station, in.Number, ref), nil, nil
	case errors.Is(err, run.ErrNotWaiting):
		return toolError("Agent %s %d of %s is not waiting for a reply.", in.Station, in.Number, ref), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("reply to %s: %w", ref, err)
	}
	result, err := answer("reply", map[string]any{
		"ref": ref, "station": in.Station, "number": in.Number, "status": string(run.Queued),
	})
	detail := struct {
		Station string `json:"station"`
		Number  int    `json:"number"`
		Text    string `json:"text"`
	}{Station: in.Station, Number: in.Number, Text: in.Text}
	return result, &change{letter: letter, number: number, action: workitem.ActionReplied, detail: detail}, err
}

func callStopRun(ctx context.Context, o *Oversight, connection string, args json.RawMessage) (run.ToolResult, *change,
	error,
) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Number  int    `json:"number"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("stop_run takes ref, station and reason as strings and number as an integer: %v", err), nil,
			nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("stop_run: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	if (in.Station == "") != (in.Number == 0) || in.Number < 0 {
		return toolError("stop_run takes a station and an agent number of 1 or more together, or neither."), nil, nil
	}
	r, refusal, err := o.runToStop(ctx, letter, number, in.Station, in.Number)
	if refusal != "" || err != nil {
		return toolError("%s", refusal), nil, err
	}
	reason := "stopped via " + connection + ": " + strings.TrimSpace(in.Reason)
	err = o.runner.StopRun(ctx, r.ID, reason)
	switch {
	case errors.Is(err, run.ErrNotRunning):
		return toolError("%s's run of %s %d is not running.", ref, r.Station, r.Number), nil, nil
	case errors.Is(err, run.ErrEndedFirst):
		return toolError("%s's run of %s %d ended before it could be stopped; get_work_item says how.", ref, r.Station,
			r.Number), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("stop run of %s: %w", ref, err)
	}
	result, err := answer("stop run", map[string]any{
		"ref": ref, "station": r.Station, "number": r.Number, "status": string(run.Failed), "failure_reason": reason,
	})
	detail := struct {
		Station string `json:"station"`
		Number  int    `json:"number"`
	}{Station: r.Station, Number: r.Number}
	return result, &change{letter: letter, number: number, action: workitem.ActionStoppedRun, detail: detail}, err
}

// runToStop finds the latest run of agent agentNumber at station of a work item, or its latest main-line run when
// station is empty, and says why it cannot be stopped when it is not running.
func (o *Oversight) runToStop(ctx context.Context, letter string, number int, station string, agentNumber int) (
	run.Run, string, error,
) {
	ref := workitem.Ref(letter, number)
	var r run.Run
	if station != "" {
		agent, err := o.workItems.AgentRun(ctx, letter, number, station, agentNumber)
		if errors.Is(err, store.ErrNotFound) {
			return run.Run{}, fmt.Sprintf("There is no agent %s %d of work item %s.", station, agentNumber, ref), nil
		}
		if err != nil {
			return run.Run{}, "", fmt.Errorf("stop run of %s: %w", ref, err)
		}
		r = agent.Run
	} else {
		runs, err := o.workItems.Runs(ctx, letter, number)
		if errors.Is(err, store.ErrNotFound) {
			return run.Run{}, fmt.Sprintf("There is no work item %s.", ref), nil
		}
		if err != nil {
			return run.Run{}, "", fmt.Errorf("stop run of %s: %w", ref, err)
		}
		found := false
		for _, mainLine := range slices.Backward(runs) {
			if mainLine.SpawnedBy == nil {
				r, found = mainLine, true
				break
			}
		}
		if !found {
			return run.Run{}, ref + " has no run yet.", nil
		}
	}
	if r.Status != run.Running {
		return run.Run{}, fmt.Sprintf("%s's run of %s %d is %s; only a running run can be stopped.", ref, r.Station,
			r.Number, r.Status), nil
	}
	return r, "", nil
}

const endWorkItemDescription = "Move a work item to End by its ref, as a run finishing toward End does, for a work " +
	"item whose PR a person merged or whose issue a person closed. Only allowed when GitHub, read now, says its PR is " +
	"merged or its issue is closed, and no run of it is queued, running or waiting; a refusal names the check that " +
	"failed. reason is kept in the work item's history."

var endWorkItemSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

func callEndWorkItem(ctx context.Context, o *Oversight, connection string, args json.RawMessage) (run.ToolResult,
	*change, error,
) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("end_work_item takes ref and reason as strings: %v", err), nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("end_work_item: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	summary := "Ended via " + connection + ": " + strings.TrimSpace(in.Reason)
	grounds, err := o.runner.EndWorkItem(ctx, letter, number, summary)
	var notEndable *run.NotEndableError
	var live *run.LiveRunError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil, nil
	case errors.As(err, &notEndable):
		return toolError("%s cannot be ended: %s; only a work item whose PR is merged or whose issue is closed can be.",
			ref, notEndable.Why), nil, nil
	case errors.As(err, &live):
		hint := "stop that run first"
		if live.Status == run.Queued {
			hint = "stop that run once it has started"
		}
		return toolError("%s cannot be ended while %s; %s.", ref, live.Error(), hint), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("end %s: %w", ref, err)
	}
	result, err := answer("end work item", map[string]any{"ref": ref, "station": run.End, "grounds": grounds})
	detail := struct {
		Grounds string `json:"grounds"`
	}{Grounds: grounds}
	return result, &change{letter: letter, number: number, action: workitem.ActionEndedWorkItem, detail: detail}, err
}

const grantReviewRoundDescription = "Give a work item that failed because a station reached its max_visits exactly " +
	"one more visit to that station, by its ref, and retry it so the round runs. Only a work item whose latest run " +
	"failed at a station's limit can be granted one; station, when given, must be that station. A later visit past " +
	"the raised limit fails again. reason is kept in the work item's history."

var grantReviewRoundSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` +
	`"station":{"type":"string","description":"The station whose limit the work item reached."},` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

func callGrantReviewRound(ctx context.Context, o *Oversight, _ string, args json.RawMessage) (run.ToolResult, *change,
	error,
) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("grant_review_round takes ref, station and reason as strings: %v", err), nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("grant_review_round: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	station, err := o.runner.GrantReviewRound(ctx, letter, number, strings.TrimSpace(in.Station))
	var notAtLimit *run.NotAtLimitError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil, nil
	case errors.As(err, &notAtLimit):
		return toolError("%s is not at a review limit: %s; only a work item whose latest run failed because a "+
			"station reached its max_visits can be granted a round.", ref, notAtLimit.Why), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	result, err := answer("grant review round", map[string]any{
		"ref": ref, "station": station, "status": string(run.Queued),
	})
	detail := struct {
		Station string `json:"station"`
	}{Station: station}
	return result, &change{letter: letter, number: number, action: workitem.ActionGrantedRound, detail: detail}, err
}

const acceptHeadDescription = "Accept a work item's PR head as reviewed, by its ref, when the head changed after the " +
	"latest review passed but only by a rebase or a re-made commit: the passing review is moved to the new head, so " +
	"merge_pr's check that the head is the reviewed one passes. Only allowed when GitHub, read now, says the new " +
	"head's tree is exactly the reviewed head's tree, so no unreviewed change can merge; a refusal names the check " +
	"that failed. reason is kept in the work item's history."

var acceptHeadSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

func callAcceptHead(ctx context.Context, o *Oversight, _ string, args json.RawMessage) (run.ToolResult, *change,
	error,
) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("accept_head takes ref and reason as strings: %v", err), nil, nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("accept_head: %q is not a work item ref such as G-12.", in.Ref), nil, nil
	}
	ref := workitem.Ref(letter, number)
	accepted, err := o.runner.AcceptHead(ctx, letter, number)
	var notAccepted *run.NotAcceptedError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil, nil
	case errors.As(err, &notAccepted):
		return toolError("%s's head cannot be accepted: %s; only a PR head whose tree equals the tree of the head its "+
			"latest passing review approved can be.", ref, notAccepted.Why), nil, nil
	case err != nil:
		return run.ToolResult{}, nil, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	result, err := answer("accept head", map[string]any{
		"ref": ref, "pr": accepted.PR, "oldHead": accepted.Old, "newHead": accepted.New, "tree": accepted.Tree,
	})
	detail := struct {
		OldHead string `json:"oldHead"`
		NewHead string `json:"newHead"`
	}{OldHead: accepted.Old, NewHead: accepted.New}
	return result, &change{letter: letter, number: number, action: workitem.ActionAcceptedHead, detail: detail}, err
}
