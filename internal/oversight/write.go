package oversight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// writeCall runs a write tool, handing history, with its Action and Detail filled in, to the action, which adds it to
// the work item's history in the same change, so a change is never left unrecorded; a refused call answers an error
// result and records nothing. connection is the calling connection's name.
type writeCall func(ctx context.Context, o *Oversight, connection string, history *factory.HistoryEntry,
	args json.RawMessage) (engine.ToolResult, error)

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
func (s ToolSet) callWrite(ctx context.Context, t Tool, args json.RawMessage) (engine.ToolResult, error) {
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
	// A write that has begun runs to its end even when the caller goes away.
	ctx = context.WithoutCancel(ctx)
	history := &factory.HistoryEntry{At: s.oversight.now(), Connection: s.connection, Reason: reason}
	return t.write(ctx, s.oversight, s.connection, history, args)
}

// withAction is history with action, and detail as JSON unless it is nil.
func withAction(history *factory.HistoryEntry, action string, detail any) (*factory.HistoryEntry, error) {
	h := *history
	h.Action = action
	if detail != nil {
		d, err := json.Marshal(detail)
		if err != nil {
			return nil, fmt.Errorf("%s: detail: %w", action, err)
		}
		h.Detail = d
	}
	return &h, nil
}

func callRetry(ctx context.Context, o *Oversight, _ string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref    string `json:"ref"`
		Note   string `json:"note"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("retry takes ref, note and reason as strings: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("retry: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	note := strings.TrimSpace(in.Note)
	history, err := withAction(history, factory.ActionRetried, struct {
		Note string `json:"note,omitempty"`
	}{Note: note})
	if err != nil {
		return engine.ToolResult{}, err
	}
	err = o.engine.Retry(ctx, letter, number, note, history)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil
	case errors.Is(err, engine.ErrNotRetryable):
		why, err := o.notRetryableWhy(ctx, letter, number)
		if err != nil {
			return engine.ToolResult{}, fmt.Errorf("retry %s: %w", ref, err)
		}
		return toolError("%s cannot be retried: %s; only a work item whose latest run failed can be.", ref, why), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("retry %s: %w", ref, err)
	}
	return answer("retry", map[string]any{"ref": ref, "status": string(factory.RunQueued)})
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

func callRefreshIssue(ctx context.Context, o *Oversight, _ string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("refresh_issue takes ref and reason as strings: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("refresh_issue: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	history, err := withAction(history, factory.ActionRefreshedIssue, nil)
	if err != nil {
		return engine.ToolResult{}, err
	}
	changed, err := o.engine.RefreshIssue(ctx, letter, number, history)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil
	case errors.Is(err, engine.ErrNoIssue):
		return toolError("%s has no GitHub issue to reread.", ref), nil
	case errors.Is(err, engine.ErrIssueUnreadable):
		return toolError("%s: %v", ref, err), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("refresh issue of %s: %w", ref, err)
	}
	return answer("refresh issue", map[string]any{"ref": ref, "changed": changed})
}

// maxReplyRunes is the longest reply, as for the UI's reply.
const maxReplyRunes = 20_000

const replyDescription = "Answer an agent that waits for the person, by its work item's ref, station and number, as " +
	"the UI's reply does: text goes to the agent as the person's reply and its run resumes once a working slot is " +
	"free; the answer says the reply was accepted. Only an agent whose latest run waits on a question can be " +
	"answered. reason is kept in the work item's history."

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

func callReply(ctx context.Context, o *Oversight, _ string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Number  int    `json:"number"`
		Text    string `json:"text"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("reply takes ref, station, text and reason as strings and number as an integer: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("reply: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	if in.Station == "" || in.Number <= 0 {
		return toolError("reply needs a station and an agent number of 1 or more."), nil
	}
	if strings.TrimSpace(in.Text) == "" || utf8.RuneCountInString(in.Text) > maxReplyRunes {
		return toolError("reply needs a text of 1 to 20,000 characters."), nil
	}
	history, err := withAction(history, factory.ActionReplied, struct {
		Station string `json:"station"`
		Number  int    `json:"number"`
		Text    string `json:"text"`
	}{Station: in.Station, Number: in.Number, Text: in.Text})
	if err != nil {
		return engine.ToolResult{}, err
	}
	err = o.engine.Reply(ctx, letter, number, in.Station, in.Number, in.Text, history)
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no agent %s %d of work item %s.", in.Station, in.Number, ref), nil
	case errors.Is(err, engine.ErrNotWaiting):
		return toolError("Agent %s %d of %s is not waiting for a reply.", in.Station, in.Number, ref), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("reply to %s: %w", ref, err)
	}
	return answer("reply", map[string]any{
		"ref": ref, "station": in.Station, "number": in.Number, "accepted": true,
	})
}

func callStopRun(ctx context.Context, o *Oversight, connection string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Number  int    `json:"number"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("stop_run takes ref, station and reason as strings and number as an integer: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("stop_run: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	if (in.Station == "") != (in.Number == 0) || in.Number < 0 {
		return toolError("stop_run takes a station and an agent number of 1 or more together, or neither."), nil
	}
	r, refusal, err := o.runToStop(ctx, letter, number, in.Station, in.Number)
	if refusal != "" || err != nil {
		return toolError("%s", refusal), err
	}
	reason := "stopped via " + connection + ": " + strings.TrimSpace(in.Reason)
	history, err = withAction(history, factory.ActionStoppedRun, struct {
		Station string `json:"station"`
		Number  int    `json:"number"`
	}{Station: r.Station, Number: r.Number})
	if err != nil {
		return engine.ToolResult{}, err
	}
	err = o.engine.StopRun(ctx, r.ID, reason, history)
	switch {
	case errors.Is(err, engine.ErrNotRunning):
		return toolError("%s's run of %s %d is not running.", ref, r.Station, r.Number), nil
	case errors.Is(err, engine.ErrEndedFirst):
		return toolError("%s's run of %s %d ended before it could be stopped; get_work_item says how.", ref, r.Station,
			r.Number), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("stop run of %s: %w", ref, err)
	}
	return answer("stop run", map[string]any{
		"ref": ref, "station": r.Station, "number": r.Number, "status": string(factory.RunFailed), "failure_reason": reason,
	})
}

// runToStop finds the latest run of agent agentNumber at station of a work item, or its latest main-line run when
// station is empty, and says why it cannot be stopped when it is not running.
func (o *Oversight) runToStop(ctx context.Context, letter string, number int, station string, agentNumber int) (
	factory.Run, string, error,
) {
	ref := factory.Ref(letter, number)
	var r factory.Run
	if station != "" {
		agent, err := o.workItems.LatestAgentRun(ctx, letter, number, station, agentNumber)
		if errors.Is(err, sqlite.ErrNotFound) {
			return factory.Run{}, fmt.Sprintf("There is no agent %s %d of work item %s.", station, agentNumber, ref), nil
		}
		if err != nil {
			return factory.Run{}, "", fmt.Errorf("stop run of %s: %w", ref, err)
		}
		r = agent
	} else {
		runs, err := o.workItems.Runs(ctx, letter, number)
		if errors.Is(err, sqlite.ErrNotFound) {
			return factory.Run{}, fmt.Sprintf("There is no work item %s.", ref), nil
		}
		if err != nil {
			return factory.Run{}, "", fmt.Errorf("stop run of %s: %w", ref, err)
		}
		found := false
		for _, mainLine := range slices.Backward(runs) {
			if mainLine.SpawnedBy == nil {
				r, found = mainLine, true
				break
			}
		}
		if !found {
			return factory.Run{}, ref + " has no run yet.", nil
		}
	}
	if r.Status != factory.RunRunning {
		return factory.Run{}, fmt.Sprintf("%s's run of %s %d is %s; only a running run can be stopped.", ref, r.Station,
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

func callEndWorkItem(ctx context.Context, o *Oversight, connection string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("end_work_item takes ref and reason as strings: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("end_work_item: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	summary := "Ended via " + connection + ": " + strings.TrimSpace(in.Reason)
	history, err := withAction(history, factory.ActionEndedWorkItem, nil)
	if err != nil {
		return engine.ToolResult{}, err
	}
	grounds, err := o.engine.EndWorkItem(ctx, letter, number, summary, history)
	var notEndable *engine.NotEndableError
	var live *engine.LiveRunError
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil
	case errors.As(err, &notEndable):
		return toolError("%s cannot be ended: %s; only a work item whose PR is merged or whose issue is closed can be.",
			ref, notEndable.Why), nil
	case errors.As(err, &live):
		return toolError("%s cannot be ended while %s; %s.", ref, live.Error(), liveRunHint(live)), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("end %s: %w", ref, err)
	}
	return answer("end work item", map[string]any{"ref": ref, "station": factory.End, "grounds": grounds})
}

// liveRunHint is what a caller can do about live so the work item can be ended; stop_run stops only a running run.
func liveRunHint(live *engine.LiveRunError) string {
	switch {
	case live.Status == factory.RunQueued:
		return "stop that run once it has started"
	case live.Status == factory.RunWaiting && live.WaitsOnSpawns:
		return "it waits for the agents it spawned and goes on once they have ended; end it after it finishes"
	case live.Status == factory.RunWaiting && live.Replied:
		return "it has the person's reply and goes on once the runner resumes it; end it after it finishes"
	case live.Status == factory.RunWaiting:
		return "answer its question with reply so it can go on and finish, then end it"
	default:
		return "stop that run first"
	}
}

const grantReviewRoundDescription = "Give a work item that failed because a station reached its max_visits exactly " +
	"one more visit to that station, by its ref, and retry it so the round runs. Only a work item whose latest run " +
	"failed at a station's limit can be granted one; station, when given, must be that station. A later visit past " +
	"the raised limit fails again. reason is kept in the work item's history."

var grantReviewRoundSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` +
	`"station":{"type":"string","description":"The station whose limit the work item reached."},` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

func callGrantReviewRound(ctx context.Context, o *Oversight, _ string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref     string `json:"ref"`
		Station string `json:"station"`
		Reason  string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("grant_review_round takes ref, station and reason as strings: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("grant_review_round: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	history, err := withAction(history, factory.ActionGrantedRound, nil)
	if err != nil {
		return engine.ToolResult{}, err
	}
	station, err := o.engine.GrantReviewRound(ctx, letter, number, strings.TrimSpace(in.Station), history)
	var notAtLimit *engine.NotAtLimitError
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil
	case errors.As(err, &notAtLimit):
		return toolError("%s is not at a review limit: %s; only a work item whose latest run failed because a "+
			"station reached its max_visits can be granted a round.", ref, notAtLimit.Why), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("grant review round to %s: %w", ref, err)
	}
	return answer("grant review round", map[string]any{"ref": ref, "station": station, "status": string(factory.RunQueued)})
}

const acceptHeadDescription = "Accept a work item's PR head as reviewed, by its ref, when the head changed after the " +
	"latest review passed but only by a rebase or a re-made commit: the passing review is moved to the new head, so " +
	"merge_pr's check that the head is the reviewed one passes. Only allowed when GitHub, read now, says the new " +
	"head's tree is exactly the reviewed head's tree, so no unreviewed change can merge; a refusal names the check " +
	"that failed. reason is kept in the work item's history."

var acceptHeadSchema = json.RawMessage(`{"type":"object","properties":{` + refSchema + `,` + reasonSchema +
	`},"required":["ref","reason"],"additionalProperties":false}`)

func callAcceptHead(ctx context.Context, o *Oversight, _ string, history *factory.HistoryEntry,
	args json.RawMessage,
) (engine.ToolResult, error) {
	var in struct {
		Ref    string `json:"ref"`
		Reason string `json:"reason"`
	}
	if err := decodeArgs(args, &in); err != nil {
		return toolError("accept_head takes ref and reason as strings: %v", err), nil
	}
	letter, number, ok := parseRef(in.Ref)
	if !ok {
		return toolError("accept_head: %q is not a work item ref such as G-12.", in.Ref), nil
	}
	ref := factory.Ref(letter, number)
	history, err := withAction(history, factory.ActionAcceptedHead, nil)
	if err != nil {
		return engine.ToolResult{}, err
	}
	accepted, err := o.engine.AcceptHead(ctx, letter, number, history)
	var notAccepted *engine.NotAcceptedError
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return toolError("There is no work item %s.", ref), nil
	case errors.As(err, &notAccepted):
		return toolError("%s's head cannot be accepted: %s; only a PR head whose tree equals the tree of the head its "+
			"latest passing review approved can be.", ref, notAccepted.Why), nil
	case err != nil:
		return engine.ToolResult{}, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	return answer("accept head", map[string]any{
		"ref": ref, "pr": accepted.PR, "oldHead": accepted.Old, "newHead": accepted.New, "tree": accepted.Tree,
	})
}
