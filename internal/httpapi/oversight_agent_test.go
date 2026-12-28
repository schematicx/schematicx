package httpapi_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
)

// installClaude makes runner's claude a fake that runs script after fakeclaude's header.
func installClaude(t *testing.T, runner *engine.Engine, script string) {
	t.Helper()
	runner.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, runner.ClaudeCommand, "#!/bin/sh\n"+fakeclaude.Header(t)+script+"\n")
}

// newOversightRunServer serves gizmo's G-1 at implement, whose agent may ask the person, through a runner set up to
// run it, and returns a client holding the owner's session.
func newOversightRunServer(t *testing.T) (c oauthClient, runner *engine.Engine) {
	t.Helper()
	workItems := testWorkItems
	workItems.Definition = definition.Fixed(factory.Definition{Factories: []factory.Factory{
		{Key: "gizmo", Name: "Gizmo", Letter: "G"},
	}})
	f := newServerWith(t, workItems)
	runner, _ = newStreamRunnerOf(t, f, factory.Station{
		Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: factory.End},
		Prompt: "Build it.", Tools: []factory.Tool{{Name: "ask_person"}},
	})
	return oauthClient{t: t, f: f, session: sessionCookie(t, f.server)}, runner
}

func runOnce(t *testing.T, runner *engine.Engine) {
	t.Helper()
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func latestRun(t *testing.T, f fixture) factory.Run {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs of G-1 = %v, %v", runs, err)
	}
	return runs[len(runs)-1]
}

func historyTexts(t *testing.T, f fixture) []string {
	t.Helper()
	var texts []string
	for _, h := range historyOfG1(t, f) {
		texts = append(texts, h.Text())
	}
	return texts
}

func TestReplyTool_ResumesTheWaitingAgentWithTheTextAndRecordsIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 asked the person, a claude that records the prompt it resumes with, and a
	// connection named "My laptop" given reply
	c, runner := newOversightRunServer(t)
	stream, err := filepath.Abs(filepath.Join("..", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	promptFile := filepath.Join(t.TempDir(), "prompt")
	installClaude(t, runner, "if [ -z \"$resume\" ]; then sed -n 1p '"+stream+"'; "+
		"tool ask_person '{\"question\":\"Which label?\"}'; sed -n 3p '"+stream+"'; exit 0; fi\n"+
		"printf '%s' \"$prompt\" > '"+promptFile+"'\nfinish_ok\ncat '"+stream+"'")
	runOnce(t, runner)
	if status := latestRun(t, c.f).Status; status != factory.RunWaiting {
		t.Fatalf("G-1's run is %s, want waiting", status)
	}
	token := c.connectWith([]string{"reply"})

	// When it replies "Use Save." and the runner runs again
	result := c.callWith(token, "reply",
		`{"ref":"G-1","station":"implement","number":1,"text":"Use Save.","reason":"The agent asked which label"}`)
	if result.IsError {
		t.Fatalf("reply = error %q", result.Content[0].Text)
	}
	runOnce(t, runner)

	// Then the reply is answered as accepted, the agent resumed with it and finished, and G-1's history records the
	// reply with the reason
	var answered map[string]any
	if err := json.Unmarshal([]byte(result.Content[0].Text), &answered); err != nil {
		t.Fatalf("reply answered %q: %v", result.Content[0].Text, err)
	}
	wantAnswer := map[string]any{"ref": "G-1", "station": "implement", "number": float64(1), "accepted": true}
	if diff := cmp.Diff(wantAnswer, answered); diff != "" {
		t.Errorf("reply answer (-want +got):\n%s", diff)
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatalf("the agent did not resume: %v", err)
	}
	if !strings.Contains(string(prompt), "Use Save.") {
		t.Errorf("resume prompt %q does not hold the reply", prompt)
	}
	if status := latestRun(t, c.f).Status; status != factory.RunDone {
		t.Errorf("G-1's run is %s, want done", status)
	}
	want := []string{"via My laptop: replied — The agent asked which label"}
	if diff := cmp.Diff(want, historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestReplyTool_RefusesAnAgentThatIsNotWaitingAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent implement 1 is running, and a connection given reply
	c := newOAuthServer(t)
	startActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"reply"})

	// When it replies to implement 1
	result := c.callWith(token, "reply",
		`{"ref":"G-1","station":"implement","number":1,"text":"Use Save.","reason":"The agent asked"}`)

	// Then the call answers a tool error saying the agent is not waiting, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "not waiting") {
		t.Errorf("reply = %+v, want a tool error saying the agent is not waiting", result)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestStopRunTool_EndsTheRunningRunAsFailedRemovesItsWorktreeAndLetsItBeRetried(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent is running in its worktree, and a connection named "My laptop" given stop_run and retry
	c, runner := newOversightRunServer(t)
	started := filepath.Join(t.TempDir(), "started")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	installClaude(t, runner, "echo started > '"+started+"'\nexec sleep 60")
	token := c.connectWith([]string{"stop_run", "retry"})
	ran := make(chan error, 1)
	go func() { ran <- runner.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for claude to start: %v", err)
	}

	// When it stops G-1's run with the reason "It loops on one test"
	result := c.callWith(token, "stop_run", `{"ref":"G-1","reason":"It loops on one test"}`)
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed with a reason naming the connection, its worktree is gone, the history records the stop, and
	// a retry is accepted
	if result.IsError {
		t.Fatalf("stop_run = error %q", result.Content[0].Text)
	}
	r := latestRun(t, c.f)
	if want := "stopped via My laptop: It loops on one test"; r.Status != factory.RunFailed || r.FailureReason != want {
		t.Errorf("G-1's run = %s %q, want failed %q", r.Status, r.FailureReason, want)
	}
	if _, err := os.Stat(filepath.Join(runner.Home, "worktrees", "G-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("G-1's worktree: stat err = %v, want it gone", err)
	}
	wantHistory := []string{"via My laptop: stopped run — It loops on one test"}
	if diff := cmp.Diff(wantHistory, historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
	if retry := c.callWith(token, "retry", `{"ref":"G-1","reason":"Try again"}`); retry.IsError {
		t.Errorf("retry = error %q, want it accepted", retry.Content[0].Text)
	}
}

func TestStopRunTool_RefusesARunThatFinishedBeforeItsProcessExitedAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent has called finish and is still running, and a connection given stop_run
	c, runner := newOversightRunServer(t)
	started := filepath.Join(t.TempDir(), "started")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	installClaude(t, runner, "finish_ok\necho started > '"+started+"'\nexec sleep 60")
	token := c.connectWith([]string{"stop_run"})
	ran := make(chan error, 1)
	go func() { ran <- runner.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for claude to start: %v", err)
	}

	// When it stops G-1's run
	result := c.callWith(token, "stop_run", `{"ref":"G-1","reason":"It looks stuck"}`)
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the call answers a tool error saying the run finished, the run is done as its finish said, and there is
	// no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "ended before it could be stopped") {
		t.Errorf("stop_run = %+v, want a tool error saying the run ended before it could be stopped", result)
	}
	if r := latestRun(t, c.f); r.Status != factory.RunDone {
		t.Errorf("G-1's run = %s %q, want done", r.Status, r.FailureReason)
	}
	if history := historyTexts(t, c.f); len(history) != 0 {
		t.Errorf("history = %q, want none", history)
	}
}

func TestStopRunTool_RefusesARunThatIsNotRunningAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, and a connection given stop_run
	c := newOAuthServer(t)
	failActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"stop_run"})

	// When it stops G-1's run
	result := c.callWith(token, "stop_run", `{"ref":"G-1","reason":"It looks stuck"}`)

	// Then the call answers a tool error saying the run is failed, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "failed") {
		t.Errorf("stop_run = %+v, want a tool error naming the failed run", result)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}
