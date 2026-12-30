package engine_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
