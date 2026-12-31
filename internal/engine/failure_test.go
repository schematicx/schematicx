package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// leftoverSleep is a script line that starts a sleep holding claude's stdout open after claude exits; the test kills it
// when it ends.
func leftoverSleep(t *testing.T) string {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "leftover")
	t.Cleanup(func() {
		pid, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(pid)))
		if err != nil {
			return
		}
		if p, err := os.FindProcess(n); err == nil {
			_ = p.Kill()
		}
	})
	return "sleep 30 & echo $! > '" + pidFile + "'"
}

// runOnceWithin runs the engine once and fails the test when it has not returned within limit.
func runOnceWithin(t *testing.T, f fixture, limit time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(limit):
		t.Fatalf("the run is still running %v after claude exited", limit)
	}
}

func TestRunOnce_EndsTheRunDoneWhenAChildOfClaudeKeepsItsOutputOpen(t *testing.T) {
	t.Parallel()

	// Given a time limit and finish grace of 1 minute and a claude that calls finish, prints the successful stream,
	// leaves a sleep holding its stdout and exits 0
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Minute
	f.engine.FinishGrace = time.Minute
	fakeClaudeStream(t, f.engine, "success.jsonl", "finish_ok\n"+leftoverSleep(t))

	// When the engine runs once
	runOnceWithin(t, f, 5*time.Second)

	// Then the run is done with the result's tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone || d.Run.InputTokens != 120 || d.Run.OutputTokens != 18 {
		t.Errorf("run = %+v, want done with 120 input and 18 output tokens", d.Run)
	}
}

func TestRunOnce_EndsTheRunFailedWithoutAResultWhenAChildOfASilentClaudeKeepsItsOutputOpen(t *testing.T) {
	t.Parallel()

	// Given a time limit and finish grace of 1 minute and a claude that leaves a sleep holding its stdout and exits 0
	// having printed nothing
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Minute
	f.engine.FinishGrace = time.Minute
	fakeClaudeScript(t, f.engine, leftoverSleep(t)+"\nexit 0")

	// When the engine runs once
	runOnceWithin(t, f, 5*time.Second)

	// Then the run is failed because claude exited without a result
	d := detail(t, f.store)
	want := "claude exited without a result"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

// failJobReports is a StoreJobReport that fails every report with err.
func failJobReports(err error) func(context.Context, int64, string, int64, []factory.Entry, string, bool) (
	factory.JobReceipt, error,
) {
	return func(context.Context, int64, string, int64, []factory.Entry, string, bool) (factory.JobReceipt, error) {
		return factory.JobReceipt{}, err
	}
}

func TestRunOnce_EndsTheRunFailedWhenAnEntryCannotBeStored(t *testing.T) {
	t.Parallel()

	// Given a claude that prints the recorded successful stream and a store whose first entry write fails
	injected := errors.New("disk I/O error")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, factory.Entry) (int64, error) { return 0, injected }
		fs.storeJobReport = failJobReports(injected)
	})
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	err := f.engine.RunOnce(t.Context())

	// Then RunOnce reports the store failure and the run is failed with a last failed entry naming it
	if !errors.Is(err, injected) {
		t.Fatalf("RunOnce = %v, want it to wrap %v", err, injected)
	}
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || !strings.Contains(d.Run.FailureReason, injected.Error()) {
		t.Fatalf("run = %+v, want failed with a reason containing %q", d.Run, injected)
	}
	if last := d.Entries[len(d.Entries)-1]; last.Kind != factory.KindFailed {
		t.Errorf("last entry kind = %q, want %q", last.Kind, factory.KindFailed)
	}
}

func TestRunOnce_StopsClaudeAndItsChildrenAtOnceWhenAnEntryCannotBeStored(t *testing.T) {
	t.Parallel()

	// Given a station with a time limit of 1 minute, a store whose first entry write fails, and a claude that starts a
	// child sleep, then prints the recorded stream over and over
	injected := errors.New("disk I/O error")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, factory.Entry) (int64, error) { return 0, injected }
		fs.storeJobReport = failJobReports(injected)
	})
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = time.Minute
	pidFile := filepath.Join(t.TempDir(), "child")
	stream := testdataPath(t, "success.jsonl")
	fakeClaudeScript(t, f.engine, "sleep 30 & echo $! > '"+pidFile+"'; while :; do cat '"+stream+"'; done")

	// When the engine runs once
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunOnce is still running 5s after the store failed, with a time limit of 1 minute")
	}

	// Then RunOnce reports the store failure and claude's child sleep is gone
	if !errors.Is(err, injected) {
		t.Fatalf("RunOnce = %v, want it to wrap %v", err, injected)
	}
	pid, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("claude did not start its child: %v", readErr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, strings.TrimSpace(string(pid))) {
		if time.Now().After(deadline) {
			t.Fatalf("child sleep %s is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunOnce_LeavesTheRunRunningWhenTheStoreCannotEndIt(t *testing.T) {
	t.Parallel()

	// Given a claude that prints the recorded successful stream and a store that fails every entry write and end
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, factory.Entry) (int64, error) {
			return 0, errors.New("disk I/O error")
		}
		fs.storeJobReport = failJobReports(errors.New("disk I/O error"))
		fs.endRunWithEntry = func(context.Context, int64, factory.Entry, factory.Status, string, factory.Finish, time.Time) (
			int64, int64, error,
		) {
			return 0, 0, errors.New("database is closed")
		}
	})
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	err := f.engine.RunOnce(t.Context())

	// Then RunOnce reports the failure and the run is still running, left for restart recovery
	if err == nil {
		t.Fatal("RunOnce = nil, want the store failure")
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunRunning {
		t.Fatalf("run = %+v, want running", d.Run)
	}
}

func TestRunOnce_StoresACallWhoseResultWasOverTheLineLimitInItsPlaceAsAnsweredWithoutItsText(t *testing.T) {
	t.Parallel()

	// Given a claude whose first tool result is padded past 10 MiB and whose second tool call ends normally
	f := newFixture(t, "")
	fakeClaudeScript(t, f.engine, "finish_ok\n"+
		`echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"Read","input":{"file_path":"a.go"}}]}}'`+"\n"+
		`printf '%s' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"'`+"\n"+
		"head -c 11534336 /dev/zero | tr '\\0' a\n"+
		`echo '"}]}}'`+"\n"+
		`echo '{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"b","name":"Read","input":{"file_path":"b.go"}}]}}'`+"\n"+
		`echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"package b"}]}}'`+"\n"+
		"cat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done, with the first call first, answered with its text not kept, and the second call after it
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	entries, err := f.store.RunEntries(t.Context(), d.Run.ID)
	if err != nil {
		t.Fatalf("read the run's entries: %v", err)
	}
	var tools []factory.ToolsData
	for _, e := range entries {
		if e.Kind != factory.KindTools {
			continue
		}
		var data factory.ToolsData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
		}
		tools = append(tools, data)
	}
	want := []factory.ToolsData{
		{Tools: []factory.ToolCall{{
			Name: "Read", Arg: "a.go", Detail: "answer not kept: its line was over the 10 MiB limit", State: factory.ToolOK, ID: "a",
			Input: `{"file_path":"a.go"}`,
		}}},
		{Tools: []factory.ToolCall{{
			Name: "Read", Arg: "b.go", Detail: "package b", State: factory.ToolOK, ID: "b", Input: `{"file_path":"b.go"}`,
			Output: "package b",
		}}},
	}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools entries (-want +got):\n%s", diff)
	}
}
