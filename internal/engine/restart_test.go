package engine_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// remoteHolder is the runner that holds the turn's job across the engine's restart.
const remoteHolder = "remote-1"

// leftTurn is what an earlier process left of G-1's running run whose turn's job a runner holds.
type leftTurn struct {
	runID int64
	jobID int64
	token string
}

// leaveRunningTurn stores what an earlier process leaves of G-1's running run whose claude turn of an hour's limit
// remoteHolder took, as a process stopped mid-turn leaves it: the run with its MCP token, deadline and grant branch, and
// the job with report 1, the message "one", stored. taken false leaves the job untaken.
func leaveRunningTurn(t *testing.T, f fixture, deadline time.Time, taken bool) leftTurn {
	t.Helper()
	ctx := t.Context()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(ctx, "G", 1, now.Add(-time.Minute), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	const token = "token-of-the-earlier-process"
	sum := sha256.Sum256([]byte(token))
	if err := f.store.SetRunMCPTokenHash(ctx, runID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetRunDeadline(ctx, runID, deadline); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetRunGrantBranch(ctx, runID, factory.BranchFor("G-1", "Label the button")); err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(runner.TurnRequest{
		RunID: runID, Ref: "G-1", Provider: factory.ProviderClaude, Model: "claude-opus-5-5",
		Prompt: "Build what the issue asks for.", TimeLimit: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := f.store.CreateJob(ctx, runID, request, now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !taken {
		return leftTurn{runID: runID, jobID: jobID, token: token}
	}
	if _, ok, err := f.store.TakeJob(ctx, remoteHolder, []int64{runID}, now.Add(-time.Second)); err != nil || !ok {
		t.Fatalf("take = %t, %v", ok, err)
	}
	if _, err := f.store.StoreJobReport(ctx, jobID, remoteHolder, 1, []factory.Entry{messageEntry(t, "one")}, "sess-1",
		false); err != nil {
		t.Fatal(err)
	}
	return leftTurn{runID: runID, jobID: jobID, token: token}
}

func messageEntry(t *testing.T, text string) factory.Entry {
	t.Helper()
	e, err := engine.OutputEntry(runner.Output{Kind: runner.Text, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// engineAfterRestart is a new Engine over f's store, clone and gateway, with f's definition and clock, as the process
// after a restart makes it, with no runner announced.
func engineAfterRestart(t *testing.T, f fixture) *engine.Engine {
	t.Helper()
	eng := &engine.Engine{
		Remote:     f.engine.Remote,
		Repos:      f.engine.Repos,
		Store:      f.store,
		Definition: f.engine.Definition,
		Logger:     f.engine.Logger,
		Now:        f.engine.Now,
	}
	setWork(t, eng, workOf(t, f.engine))
	t.Cleanup(eng.StopMeasures)
	return eng
}

// runInBackground runs eng once in the background, as its Run loop would, and returns the wait for its end.
func runInBackground(t *testing.T, eng *engine.Engine) (wait func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	ran := make(chan error, 1)
	go func() { ran <- eng.RunOnce(ctx) }()
	return func() {
		defer cancel()
		if err := <-ran; err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	}
}

// report sends report number of left's job from remoteHolder with the message text, and end when not nil.
func report(t *testing.T, eng *engine.Engine, left leftTurn, number int64, text string, end *runner.TurnEnd) (bool,
	int64,
) {
	t.Helper()
	stored, expected, _, err := eng.ReportJob(t.Context(), remoteHolder, left.jobID, number,
		[]runner.Output{{Kind: runner.Text, Text: text}}, "", end)
	if err != nil {
		t.Fatalf("report %d: %v", number, err)
	}
	return stored, expected
}

// callFinish calls finish as left's agent, through its MCP token.
func callFinish(t *testing.T, eng *engine.Engine, left leftTurn) {
	t.Helper()
	tools, ok, err := eng.MCPTools(t.Context(), left.token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	result, err := tools.Call(t.Context(), "finish", json.RawMessage(fakeclaude.OKFinishArgs))
	if err != nil || result.IsError {
		t.Fatalf("finish = %+v, %v; want accepted", result, err)
	}
}

// waitForStatus waits until events brings a change to status.
func waitForStatus(t *testing.T, events <-chan engine.Event, status factory.Status) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Status == status {
				return
			}
		case <-timeout:
			t.Fatalf("no change to %s came", status)
		}
	}
}

var endOfTurn = &runner.TurnEnd{SawResult: true, Session: "sess-1"}

func TestRecover_GoesOnWithARunWhoseRunnerStillHoldsItsJobAndEndsItDone(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder took and stored report 1 of before the engine restarted
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)

	// When the restarted engine recovers, and remoteHolder sends reports 2 and 3 and the end with a finish call in between
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	report(t, eng, left, 2, "two", nil)
	callFinish(t, eng, left)
	report(t, eng, left, 3, "three", endOfTurn)
	wait()

	// Then the run is done and holds each message once, in order
	d := detail(t, f.store)
	if d.Run.ID != left.runID || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want run %d done", d.Run, left.runID)
	}
	if diff := cmp.Diff([]string{"one", "two", "three"}, messageTexts(t, d.Entries)); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

func TestRecover_ConfirmsAReportSentAgainAfterTheRestartWithoutStoringItTwice(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, recovered, and report 2 sent to the new engine
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	report(t, eng, left, 2, "two", nil)

	// When remoteHolder sends report 2 again
	stored, expected := report(t, eng, left, 2, "two", nil)

	// Then it is answered as already stored, and the run holds "two" once
	if stored || expected != 0 {
		t.Errorf("report 2 again = stored %t, expected %d; want not stored, expected 0", stored, expected)
	}
	callFinish(t, eng, left)
	report(t, eng, left, 3, "three", endOfTurn)
	wait()
	if diff := cmp.Diff([]string{"one", "two", "three"}, messageTexts(t, detail(t, f.store).Entries)); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

func TestRecover_FailsARunWhoseRunnerDoesNotComeBackSoItCanBeRetried(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, and a restarted engine on the real clock that waits
	// 100 ms for its runner
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := engineAfterRestart(t, f)
	eng.Now = time.Now
	eng.RunnerReturnWait = 100 * time.Millisecond
	eng.Events = &engine.Events{}
	events, unsubscribe := eng.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine recovers and remoteHolder neither extends nor reports on the job
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	waitForStatus(t, events, factory.RunFailed)

	// Then the run failed with RunnerLostReason, its worktree's removal is stored, and Retry queues G-1 again
	d := detail(t, f.store)
	if d.Run.ID != left.runID || d.Run.Status != factory.RunFailed || d.Run.FailureReason != engine.RunnerLostReason {
		t.Fatalf("run = %+v, want run %d failed with %q", d.Run, left.runID, engine.RunnerLostReason)
	}
	due, err := f.store.DueCleanups(t.Context(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	removal := factory.Cleanup{
		Kind: factory.CleanupRemove, WorkItem: "G-1", Repo: "acme/widgets", RunID: left.runID, ClaimBranch: true,
	}
	found := false
	for _, c := range due {
		found = found || (c.Kind == removal.Kind && c.WorkItem == removal.WorkItem && c.Repo == removal.Repo &&
			c.RunID == removal.RunID && c.ClaimBranch && c.SpawnRunID == 0)
	}
	if !found {
		t.Errorf("due clean-ups = %+v, want %+v among them", due, removal)
	}
	if err := eng.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if last := runs[len(runs)-1]; last.Status != factory.RunQueued {
		t.Errorf("latest run = %+v, want queued", last)
	}
}

func TestRecover_FailsARunWithTheRestartReasonWhenItsJobIsNotLive(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		taken bool
		ended bool
	}{
		{name: "never taken"},
		{name: "taken and ended", taken: true, ended: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run left by an earlier process whose job is not taken or has ended
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), tt.taken)
			if tt.ended {
				if err := f.store.EndJob(t.Context(), left.jobID); err != nil {
					t.Fatal(err)
				}
			}
			eng := engineAfterRestart(t, f)

			// When the restarted engine recovers
			if err := eng.Recover(t.Context()); err != nil {
				t.Fatalf("Recover: %v", err)
			}

			// Then the run is failed with RestartReason
			d := detail(t, f.store)
			if d.Run.ID != left.runID || d.Run.Status != factory.RunFailed || d.Run.FailureReason != engine.RestartReason {
				t.Errorf("run = %+v, want run %d failed with %q", d.Run, left.runID, engine.RestartReason)
			}
		})
	}
}

func TestRecover_FailsARunWithTheRestartReasonAtOnceWhenTheProcessesOwnRunnerHeldItsJob(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder took before the restart, and an engine whose own runner is remoteHolder
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := engineAfterRestart(t, f)
	eng.ProcessHolder = remoteHolder

	// When the restarted engine recovers
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}

	// Then the run is failed with RestartReason without waiting for its runner
	d := detail(t, f.store)
	if d.Run.ID != left.runID || d.Run.Status != factory.RunFailed || d.Run.FailureReason != engine.RestartReason {
		t.Errorf("run = %+v, want run %d failed with %q", d.Run, left.runID, engine.RestartReason)
	}
}

func TestRecover_KeepsAndRenewsTheGrantOfARunItGoesOnWithAndEndsTheOthers(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, and an ended run 99, both of whose grants a
	// restarted gateway kept
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	const ended = 99
	for _, id := range []int64{left.runID, ended} {
		if _, err := f.engine.Remote.GrantRun(t.Context(), factory.RunGrant{
			RunID: id, Repo: "Acme/Widgets", Until: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	f.gateway.restart(t)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)

	// When the restarted engine recovers
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)

	// Then G-1's run holds the authorization its renewed grant answered, the gateway renews it again, and refuses to
	// renew run 99's
	if eng.RunAuthorization(left.runID) == "" {
		t.Error("the run holds no authorization, want the one its renewal answered")
	}
	if _, err := f.engine.Remote.RenewRun(t.Context(), factory.RunGrant{
		RunID: left.runID, Repo: "Acme/Widgets", Until: time.Now().Add(time.Hour),
	}); err != nil {
		t.Errorf("renew G-1's run = %v, want its grant kept", err)
	}
	if _, err := f.engine.Remote.RenewRun(t.Context(), factory.RunGrant{
		RunID: ended, Repo: "Acme/Widgets", Until: time.Now().Add(time.Hour),
	}); err == nil {
		t.Error("renew run 99 = nil, want its grant ended")
	}
	callFinish(t, eng, left)
	report(t, eng, left, 2, "two", endOfTurn)
	wait()
}

func TestRecover_StopsARunItGoesOnWithAtItsStoredDeadline(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, with its deadline 300 ms from now
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(300*time.Millisecond), true)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)

	// When the restarted engine recovers, remoteHolder extends the job until it is told to stop, and then ends the turn
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	var stop *runner.TurnStop
	for stop == nil {
		_, ok, s, err := eng.ExtendJob(t.Context(), remoteHolder, left.jobID)
		if err != nil || !ok {
			t.Fatalf("extend = %t, %v; want extended", ok, err)
		}
		stop = s
	}
	report(t, eng, left, 2, "two", &runner.TurnEnd{ExitFailed: true, ExitReason: "killed"})
	wait()

	// Then the turn's stop was the time limit, and the run failed with the time limit's reason
	if stop.Cause != runner.StopTimeLimit {
		t.Errorf("stop = %+v, want the time limit", stop)
	}
	d := detail(t, f.store)
	want := "stopped at the time limit of 1h"
	if d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRecover_FailsARunWithTheTimeLimitsReasonWhenItsRunnerStoppedItAtItsOwnDeadline(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, with its stored deadline an hour away
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)

	// When the restarted engine recovers and remoteHolder ends the turn as one it stopped at its own time limit
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	report(t, eng, left, 2, "two", &runner.TurnEnd{ExitFailed: true, ExitReason: "killed", TimedOut: true})
	wait()

	// Then the run failed with the time limit's reason
	d := detail(t, f.store)
	want := "stopped at the time limit of 1h"
	if d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

// recovered is a new Engine over f, as after a restart, with remoteHolder announced, that has recovered. It waits a day
// for its runners, and its turns run under a context that never ends, so a later restart leaves it as a stopped process
// leaves its own: its turns wait and end nothing.
func recovered(t *testing.T, f fixture) *engine.Engine {
	t.Helper()
	eng := engineAfterRestart(t, f)
	eng.RunnerReturnWait = 24 * time.Hour
	announce(t, eng, remoteHolder)
	if err := eng.Recover(context.WithoutCancel(t.Context())); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return eng
}

// restartIf is a recovered engine over f when restart, else eng.
func restartIf(t *testing.T, f fixture, eng *engine.Engine, restart bool) *engine.Engine {
	t.Helper()
	if !restart {
		return eng
	}
	return recovered(t, f)
}

var restarts = []struct {
	name    string
	restart bool
}{
	{name: "without a restart"},
	{name: "with a restart", restart: true},
}

// callTool calls the tool name with args as the agent whose MCP token is token.
func callTool(t *testing.T, eng *engine.Engine, token, name, args string) engine.ToolResult {
	t.Helper()
	tools, ok, err := eng.MCPTools(t.Context(), token)
	if err != nil || !ok {
		t.Fatalf("MCPTools = %t, %v; want the run's tools", ok, err)
	}
	result, err := tools.Call(t.Context(), name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

// takeTurn takes the next turn job eng gives remoteHolder.
func takeTurn(t *testing.T, eng *engine.Engine) (int64, runner.TurnRequest) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	jobID, req, ok, err := eng.TakeJob(ctx, remoteHolder)
	if err != nil || !ok {
		t.Fatalf("take = %t, %v; want a turn", ok, err)
	}
	return jobID, req
}

// finishTurn calls finish with fakeclaude.OKFinishArgs through the MCP token in req's URL, then ends job jobID's turn.
func finishTurn(t *testing.T, eng *engine.Engine, jobID int64, req runner.TurnRequest) {
	t.Helper()
	token := req.MCPURL[strings.LastIndex(req.MCPURL, "/")+1:]
	if result := callTool(t, eng, token, "finish", fakeclaude.OKFinishArgs); result.IsError {
		t.Fatalf("finish = %+v, want accepted", result)
	}
	if _, _, _, err := eng.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn); err != nil {
		t.Fatalf("end the turn of job %d: %v", jobID, err)
	}
}

func TestRecover_EndsARunWhoseAgentFinishedBeforeTheRestartDoneWithThatFinish(t *testing.T) {
	t.Parallel()
	for _, tt := range restarts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run going on after a restart, whose agent calls finish
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := recovered(t, f)
			callFinish(t, eng, left)

			// When the engine restarts, or not, and remoteHolder ends the turn
			eng = restartIf(t, f, eng, tt.restart)
			wait := runInBackground(t, eng)
			report(t, eng, left, 2, "two", endOfTurn)
			wait()

			// Then the run is done with the finish's summary, short phrase and exit
			d := detail(t, f.store)
			want := factory.Finish{
				Summary: "The button gets the label Save.\nNext: **End**", Short: "labelled the button", Next: factory.End,
			}
			if diff := cmp.Diff(want, d.Run.Finish); d.Run.Status != factory.RunDone || diff != "" {
				t.Errorf("run %+v; finish (-want +got):\n%s", d.Run, diff)
			}
		})
	}
}

func TestRecover_RefusesASecondFinishAfterTheRestartAsBeforeIt(t *testing.T) {
	t.Parallel()
	for _, tt := range restarts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run going on after a restart, whose agent called finish
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := recovered(t, f)
			callFinish(t, eng, left)

			// When the engine restarts, or not, and the agent calls finish again with another summary
			eng = restartIf(t, f, eng, tt.restart)
			second := callTool(t, eng, left.token, "finish", `{"summary":"Something else.","short":"did more"}`)

			// Then the second finish answers that the run has ended, and the run ends done with the first
			want := engine.ToolResult{
				Text:    "the run has ended, so it can no longer change the ticket; end your turn",
				IsError: true,
			}
			if diff := cmp.Diff(want, second); diff != "" {
				t.Errorf("second finish (-want +got):\n%s", diff)
			}
			wait := runInBackground(t, eng)
			report(t, eng, left, 2, "two", endOfTurn)
			wait()
			if d := detail(t, f.store); d.Run.Status != factory.RunDone || d.Run.Finish.Short != "labelled the button" {
				t.Errorf("run = %+v, want done with the first finish", d.Run)
			}
		})
	}
}

func TestRecover_FailsTheRunAtTheThirdInvalidOutcomeCountingThoseBeforeTheRestart(t *testing.T) {
	t.Parallel()
	for _, tt := range restarts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run at a station with outcomes going on after a restart, whose agent called finish twice
			// with an unknown outcome
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			withOutcomes(f)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := recovered(t, f)
			const wrong = `{"outcome":"ship","summary":"Looked it over.","short":"approved it"}`
			for range 2 {
				if result := callTool(t, eng, left.token, "finish", wrong); !result.IsError {
					t.Fatalf("finish = %+v, want refused", result)
				}
			}

			// When the engine restarts, or not, the agent calls finish a third time with it, and remoteHolder ends
			// the turn
			eng = restartIf(t, f, eng, tt.restart)
			third := callTool(t, eng, left.token, "finish", wrong)
			wait := runInBackground(t, eng)
			report(t, eng, left, 2, "two", endOfTurn)
			wait()

			// Then the third call told the agent to stop, and the run failed with NoValidOutcomeReason
			if !third.IsError || !strings.Contains(third.Text, "Stop now") {
				t.Errorf("third finish = %+v, want an error telling the agent to stop", third)
			}
			d := detail(t, f.store)
			if d.Run.Status != factory.RunFailed || d.Run.FailureReason != engine.NoValidOutcomeReason {
				t.Errorf("run = %+v, want failed with %q", d.Run, engine.NoValidOutcomeReason)
			}
		})
	}
}

func TestRecover_KeepsARunWhoseAgentAskedBeforeTheRestartWaitingUntilAReplyResumesIt(t *testing.T) {
	t.Parallel()
	for _, tt := range restarts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run at a station listing ask_person going on after a restart, whose agent asks the person
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			withAskPerson(f)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := recovered(t, f)
			if result := callTool(t, eng, left.token, "ask_person", `{"question":"Which colour?"}`); result.IsError {
				t.Fatalf("ask_person = %+v, want accepted", result)
			}

			// When the engine restarts, or not, before the asking turn ends, the agent asks again, the person
			// replies, remoteHolder ends the turn and takes the next one, whose agent finishes
			eng = restartIf(t, f, eng, tt.restart)
			waiting := detail(t, f.store).Run
			again := callTool(t, eng, left.token, "ask_person", `{"question":"And the size?"}`)
			if err := eng.Reply(t.Context(), "G", 1, "implement", 1, "Blue", nil); err != nil {
				t.Fatalf("Reply: %v", err)
			}
			wait := runInBackground(t, eng)
			report(t, eng, left, 2, "two", endOfTurn)
			jobID, req := takeTurn(t, eng)
			finishTurn(t, eng, jobID, req)
			wait()

			// Then the run waited with the question, the second ask answered that the agent already asked, the next
			// turn resumed the session with the reply, and the run ended done
			if waiting.Status != factory.RunWaiting || waiting.Question != "Which colour?" {
				t.Errorf("run before the reply = %+v, want waiting with the question", waiting)
			}
			wantAgain := engine.ToolResult{Text: "you already asked; end your turn", IsError: true}
			if diff := cmp.Diff(wantAgain, again); diff != "" {
				t.Errorf("second ask (-want +got):\n%s", diff)
			}
			if req.RunID != left.runID || req.Session != "sess-1" ||
				!strings.Contains(req.Prompt, "<person_reply>\nBlue\n</person_reply>") {
				t.Errorf("next turn = run %d, session %q, prompt %q; want run %d resuming sess-1 with the reply",
					req.RunID, req.Session, req.Prompt, left.runID)
			}
			if d := detail(t, f.store); d.Run.ID != left.runID || d.Run.Status != factory.RunDone {
				t.Errorf("run = %+v, want run %d done", d.Run, left.runID)
			}
		})
	}
}

func TestRecover_CollectsASpawnerParkedOnItsSpawnsBeforeTheRestartOnceTheyEnd(t *testing.T) {
	t.Parallel()
	for _, tt := range restarts {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run at build going on after a restart, whose agent spawns a review, which fails as the run
			// has no worktree to branch it from, and waits for it
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			withSpawns(t, f)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := recovered(t, f)
			if result := callTool(t, eng, left.token, "spawn", labelSpawnArgs); result.IsError {
				t.Fatalf("spawn = %+v, want accepted", result)
			}
			if result := callTool(t, eng, left.token, "wait", `{}`); result.IsError {
				t.Fatalf("wait = %+v, want accepted", result)
			}

			// When the engine restarts, or not, before the waiting turn ends, remoteHolder ends it and takes the
			// spawner's next turn, whose agent finishes
			eng = restartIf(t, f, eng, tt.restart)
			waiting := detail(t, f.store).Run
			wait := runInBackground(t, eng)
			report(t, eng, left, 2, "two", endOfTurn)
			spawnerJob, spawner := takeTurn(t, eng)
			finishTurn(t, eng, spawnerJob, spawner)
			wait()

			// Then the spawner waited on its spawns, its next turn resumed its session with the review's result, and
			// the run ended done
			if waiting.Status != factory.RunWaiting || !waiting.WaitsOnSpawns {
				t.Errorf("spawner before its spawn ended = %+v, want waiting on its spawns", waiting)
			}
			result := "Title: Review the label\nOutcome: failed"
			if spawner.RunID != left.runID || spawner.Session != "sess-1" || !strings.Contains(spawner.Prompt, result) {
				t.Errorf("spawner's next turn = run %d, session %q, prompt %q; want run %d resuming sess-1 with the "+
					"review's result", spawner.RunID, spawner.Session, spawner.Prompt, left.runID)
			}
			if runs := runsOfG1(t, f); runs[0].ID != left.runID || runs[0].Status != factory.RunDone {
				t.Errorf("runs = %+v, want run %d done", runs, left.runID)
			}
		})
	}
}

func TestRecover_GivesTheReminderTurnAfterTheRestartAnMCPURLItsAgentFinishesThrough(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose job remoteHolder holds across a restart, recovered
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	eng := recovered(t, f)
	wait := runInBackground(t, eng)

	// When remoteHolder ends the turn without a finish call, takes the reminder turn, and its agent finishes through
	// the turn's MCP URL
	report(t, eng, left, 2, "two", endOfTurn)
	jobID, req := takeTurn(t, eng)
	finishTurn(t, eng, jobID, req)
	wait()

	// Then the reminder turn resumed the session, and the run is done
	if req.RunID != left.runID || req.Session != "sess-1" || req.MCPURL == "" {
		t.Errorf("reminder turn = run %d, session %q, MCP URL %q; want run %d resuming sess-1 with an MCP URL",
			req.RunID, req.Session, req.MCPURL, left.runID)
	}
	if d := detail(t, f.store); d.Run.ID != left.runID || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want run %d done", d.Run, left.runID)
	}
}

func TestRecover_GivesTheReminderTurnOnlyTheTimeLeftUntilTheRunsDeadline(t *testing.T) {
	t.Parallel()

	// Given G-1's run of an hour's limit whose job remoteHolder holds across a restart, with 30 minutes of it left
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	left := leaveRunningTurn(t, f, time.Now().Add(30*time.Minute), true)
	eng := recovered(t, f)
	wait := runInBackground(t, eng)

	// When remoteHolder ends the turn without a finish call and takes the reminder turn
	report(t, eng, left, 2, "two", endOfTurn)
	jobID, req := takeTurn(t, eng)

	// Then the reminder turn may last no more than the 30 minutes left and the 10s an extension waits at most
	if req.TimeLimit <= 0 || req.TimeLimit > 30*time.Minute+10*time.Second {
		t.Errorf("reminder turn's time limit = %s, want above 0 and at most 30m10s", req.TimeLimit)
	}
	finishTurn(t, eng, jobID, req)
	wait()
}

func TestRecover_FailsARunThatAskedWhoseRunnerDoesNotComeBackSoItCanBeRetried(t *testing.T) {
	t.Parallel()

	// Given G-1's run at a station listing ask_person whose job remoteHolder holds across a restart, whose agent asked
	// the person, and a restarted engine on the real clock that waits 100 ms for its runner
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	withAskPerson(f)
	left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
	if result := callTool(t, recovered(t, f), left.token, "ask_person", `{"question":"Which colour?"}`); result.IsError {
		t.Fatalf("ask_person = %+v, want accepted", result)
	}
	eng := engineAfterRestart(t, f)
	eng.Now = time.Now
	eng.RunnerReturnWait = 100 * time.Millisecond
	eng.Events = &engine.Events{}
	events, unsubscribe := eng.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine recovers and remoteHolder neither extends nor reports on the job
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	waitForStatus(t, events, factory.RunFailed)

	// Then the run failed with RunnerLostReason, and Retry queues G-1 again
	d := detail(t, f.store)
	if d.Run.ID != left.runID || d.Run.Status != factory.RunFailed || d.Run.FailureReason != engine.RunnerLostReason {
		t.Fatalf("run = %+v, want run %d failed with %q", d.Run, left.runID, engine.RunnerLostReason)
	}
	if err := eng.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runs := runsOfG1(t, f)
	if last := runs[len(runs)-1]; last.Status != factory.RunQueued {
		t.Errorf("latest run = %+v, want queued", last)
	}
}

func TestRecover_CountsTheReattachedRunsPlaceOnItsRunner(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name           string
		announceBefore bool
	}{
		{name: "announced before the recovery", announceBefore: true},
		{name: "announced again after the recovery"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run whose job remoteHolder holds across a restart, and remoteHolder announcing itself with
			// one place before or after the restarted engine recovers
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := engineAfterRestart(t, f)
			if tt.announceBefore {
				announce(t, eng, remoteHolder)
			}
			if err := eng.Recover(t.Context()); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			if !tt.announceBefore {
				announce(t, eng, remoteHolder)
			}

			// When asking how many places are held on remoteHolder while the run goes on, and after it ended
			during, err := eng.HeldPlaces(t.Context(), remoteHolder)
			if err != nil {
				t.Fatal(err)
			}
			wait := runInBackground(t, eng)
			callFinish(t, eng, left)
			report(t, eng, left, 2, "two", endOfTurn)
			wait()

			// Then the run held one place while it went on, and none once it ended
			if during != 1 {
				t.Errorf("held while the run goes on = %d, want 1", during)
			}
			waitUntilHeld(t, eng, 0)
		})
	}
}

// waitUntilHeld waits until eng counts want places held on remoteHolder.
func waitUntilHeld(t *testing.T, eng *engine.Engine, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		held, err := eng.HeldPlaces(t.Context(), remoteHolder)
		if err != nil {
			t.Fatal(err)
		}
		if held == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("held = %d after 10s, want %d", held, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunOnce_LeavesATurnOfASeparateRunnerGoingWhenTheEngineShutsDownForTheRestartToGoOnWith(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder, a runner of its own, took
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)

	// When the engine shuts down, and a restarted engine recovers and remoteHolder finishes the turn
	shutDown()
	if err := <-ran; err == nil || err.Error() != context.Canceled.Error() {
		t.Fatalf("RunOnce = %v, want only %v", err, context.Canceled)
	}
	_, _, _, extendErr := f.engine.ExtendJob(t.Context(), remoteHolder, jobID)
	stillRunning := detail(t, f.store).Run.Status
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	finishTurn(t, eng, jobID, req)
	wait()

	// Then the shut-down engine answered remoteHolder's extension as detached, which the runner sends again, the run
	// stayed running, and the restarted engine ended it done
	if !errors.Is(extendErr, factory.ErrJobDetached) {
		t.Errorf("extension after the shutdown = %v, want %v", extendErr, factory.ErrJobDetached)
	}
	if stillRunning != factory.RunRunning {
		t.Errorf("run after the shutdown = %s, want running", stillRunning)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_AnswersTheLastReportOfATurnLeftToItsRunnerAsDetachedForTheRestartedEngineToStore(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder took and whose agent called finish, and an engine that shut down
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)
	token := req.MCPURL[strings.LastIndex(req.MCPURL, "/")+1:]
	if result := callTool(t, f.engine, token, "finish", fakeclaude.OKFinishArgs); result.IsError {
		t.Fatalf("finish = %+v, want accepted", result)
	}
	shutDown()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce = %v, want %v", err, context.Canceled)
	}

	// When remoteHolder sends the turn's last report to the shut-down engine, then again to the restarted one
	_, _, _, oldErr := f.engine.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn)
	eng := engineAfterRestart(t, f)
	announce(t, eng, remoteHolder)
	if err := eng.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	wait := runInBackground(t, eng)
	stored, _, _, newErr := eng.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn)
	wait()

	// Then the shut-down engine answered it as detached, and the restarted engine stored it and ended the run done
	if !errors.Is(oldErr, factory.ErrJobDetached) {
		t.Errorf("report to the shut-down engine = %v, want %v", oldErr, factory.ErrJobDetached)
	}
	if newErr != nil || !stored {
		t.Errorf("report to the restarted engine = %t, %v; want stored", stored, newErr)
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_EndsARunDoneWhoseLastReportWasStoredAsTheEngineShutDown(t *testing.T) {
	t.Parallel()

	// Given G-1's run whose turn remoteHolder took and whose agent called finish, and a last report stored just as the
	// engine's shutdown is about to leave the turn to remoteHolder
	f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
	announce(t, f.engine, remoteHolder)
	ctx, shutDown := context.WithCancel(t.Context())
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(ctx) }()
	jobID, req := takeTurn(t, f.engine)
	token := req.MCPURL[strings.LastIndex(req.MCPURL, "/")+1:]
	if result := callTool(t, f.engine, token, "finish", fakeclaude.OKFinishArgs); result.IsError {
		t.Fatalf("finish = %+v, want accepted", result)
	}
	f.engine.BeforeDetach(func() {
		if _, _, _, err := f.engine.ReportJob(t.Context(), remoteHolder, jobID, 1, nil, "", endOfTurn); err != nil {
			t.Errorf("last report: %v", err)
		}
	})

	// When the engine shuts down
	shutDown()
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce = %v, want %v", err, context.Canceled)
	}

	// Then the shut-down engine ended the run done with that report
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRun_ReturnsOnceARunItWentOnWithAfterTheRestartHasEnded(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		run  func(context.Context, *engine.Engine)
	}{
		{name: "Run", run: func(ctx context.Context, eng *engine.Engine) { eng.Run(ctx) }},
		{name: "RunOnce", run: func(ctx context.Context, eng *engine.Engine) { _ = eng.RunOnce(ctx) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's run going on after a restart, whose agent called finish and whose turn's end comes as the
			// engine runs, with the run's end held for up to a second unless the engine's run returns first
			f := newFixtureWithoutRunner(t, "", issueItem(7, "The save button has no label."), nil)
			left := leaveRunningTurn(t, f, time.Now().Add(time.Hour), true)
			eng := engineAfterRestart(t, f)
			eng.RunnerReturnWait = 24 * time.Hour
			ending := make(chan struct{})
			ran := make(chan struct{})
			var once sync.Once
			var returnedFirst atomic.Bool
			eng.BeforeCallsWait(func() {
				once.Do(func() {
					close(ending)
					select {
					case <-ran:
						returnedFirst.Store(true)
					case <-time.After(time.Second):
					}
				})
			})
			announce(t, eng, remoteHolder)
			ctx, shutDown := context.WithCancel(t.Context())
			defer shutDown()
			if err := eng.Recover(ctx); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			callFinish(t, eng, left)
			go func() {
				defer close(ran)
				tt.run(ctx, eng)
			}()
			report(t, eng, left, 2, "two", endOfTurn)
			<-ending

			// When the engine is stopped while the run ends
			shutDown()
			<-ran

			// Then the engine's run returned after the run ended, done
			if returnedFirst.Load() {
				t.Error("the engine's run returned before the run it went on with had ended")
			}
			if d := detail(t, f.store); d.Run.Status != factory.RunDone {
				t.Errorf("run = %+v, want done", d.Run)
			}
		})
	}
}
