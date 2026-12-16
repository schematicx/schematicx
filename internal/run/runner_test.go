package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

var now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

type fixture struct {
	store  *store.Store
	runner *run.Runner
	clone  string
	home   string
	dbPath string
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// newFixture makes a clone of acme/widgets with one commit, a migrated store holding work item G-1 at station
// implement, and a runner for a factory gizmo whose implement station leads to review and has its own model when
// stationModel is set. The runner's MCP endpoints are served by the real router.
func newFixture(t *testing.T, stationModel string) fixture {
	t.Helper()
	return newFixtureWithBody(t, stationModel, "The save button has no label.")
}

// newFixtureWithBody is newFixture with body as G-1's issue body.
func newFixtureWithBody(t *testing.T, stationModel, body string) fixture {
	t.Helper()
	return newFixtureWithStore(t, stationModel, body, nil)
}

// newFaultFixture is newFixture with the runner's store wrapped in a faultStore that faults sets up. The wrapper is in
// place before the MCP server starts, as the server reads the runner's store from its own goroutines.
func newFaultFixture(t *testing.T, faults func(*faultStore)) fixture {
	t.Helper()
	return newFixtureWithStore(t, "", "The save button has no label.", func(s *store.Store) run.Store {
		fs := &faultStore{Store: s}
		faults(fs)
		return fs
	})
}

// newFixtureWithStore is newFixtureWithBody with the runner's store made by wrap from the real one; nil uses it as is.
func newFixtureWithStore(t *testing.T, stationModel, body string, wrap func(*store.Store) run.Store) fixture {
	t.Helper()
	clone := t.TempDir()
	gitIn(t, clone, "init", "--quiet")
	gitIn(t, clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "schematicx.db")
	s, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	_, err = s.InsertWorkItem(t.Context(), workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Label the button",
		Body: body, Author: "octocat", IssueCreatedAt: now.Add(-time.Hour),
		Station: "implement", CreatedAt: now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	def := definition.Definition{Factories: []definition.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5",
		Stations: []definition.Station{{
			Name:     "implement",
			StartsOn: definition.StartsOn{Label: "ready"},
			Tools:    []definition.Tool{{Name: "Edit"}, {Name: "Bash"}},
			Next:     definition.Next{Station: "review"},
			Model:    stationModel,
			Prompt:   "Build what the issue asks for.",
		}},
	}}}
	var runStore run.Store = s
	if wrap != nil {
		runStore = wrap(s)
	}
	runner := &run.Runner{
		Store:      runStore,
		Definition: def,
		Repos:      []config.Repo{{Path: clone, GitHub: "Acme/Widgets"}},
		Home:       home,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:        func() time.Time { return now },
	}
	serveMCP(t, s, runner)
	return fixture{store: s, runner: runner, clone: clone, home: home, dbPath: dbPath}
}

// fakeClaude puts a claude first on PATH that runs script, then calls finish with fakeclaude.OKFinishArgs and prints the
// recorded successful stream.
func fakeClaude(t *testing.T, script string) {
	t.Helper()
	fakeClaudeStream(t, "success.jsonl", script+"\nfinish_ok")
}

// fakeClaudeStream puts a claude first on PATH that runs script, then prints the recorded stream testdata/name.
func fakeClaudeStream(t *testing.T, name, script string) {
	t.Helper()
	fakeClaudeScript(t, script+"\ncat '"+testdataPath(t, name)+"'")
}

func detail(t *testing.T, s *store.Store) store.WorkItemDetail {
	t.Helper()
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	return d
}

func TestRunOnce_EndsTheRunDoneWithTheIssueMessageAndDoneEntriesInOrder(t *testing.T) {
	// Given work item G-1 with no run and a claude that calls finish and prints the recorded successful stream
	f := newFixture(t, "")
	fakeClaude(t, "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done and holds the issue, the assistant's text and finish's summary with its Next line, in order
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done || !d.Run.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, want done, ended at %v", d.Run, now)
	}
	type entry struct {
		Kind string
		Data map[string]string
	}
	got := make([]entry, 0, len(d.Entries))
	for _, e := range d.Entries {
		var data map[string]string
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
		}
		got = append(got, entry{Kind: e.Kind, Data: data})
	}
	want := []entry{
		{Kind: "issue", Data: map[string]string{
			"title": "Label the button", "body": "The save button has no label.", "label": "ready",
			"at": "2026-12-16T09:00:00Z",
		}},
		{Kind: "message", Data: map[string]string{"text": "I read the issue and the code; the button needs a label."}},
		{Kind: "done", Data: map[string]string{
			"at": "2026-12-16T09:00:00Z", "text": "The button gets the label Save.\nNext: **Review**",
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}

func TestRunOnce_RemovesTheWorktreeAndKeepsTheBranch(t *testing.T) {
	// Given work item G-1 with no run and a claude that prints the recorded successful stream
	f := newFixture(t, "")
	fakeClaude(t, "")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the worktree folder is gone and the clone has the branch schematicx/G-1
	if _, err := os.Stat(filepath.Join(f.home, "worktrees", "G-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree: %v, want it gone", err)
	}
	gitIn(t, f.clone, "rev-parse", "--verify", "--quiet", "refs/heads/schematicx/G-1")
}

type claudeCall struct {
	dir  string
	args []string
	// mcpToolTimeout is the MCP_TOOL_TIMEOUT claude was started with.
	mcpToolTimeout string
}

// recordClaude puts a claude on PATH that writes its working dir, arguments and MCP_TOOL_TIMEOUT to files and returns
// a reader of them.
func recordClaude(t *testing.T) func() claudeCall {
	t.Helper()
	out := t.TempDir()
	fakeClaude(t, `pwd -P > '`+out+`/dir'
printf '%s' "$MCP_TOOL_TIMEOUT" > '`+out+`/timeout'
for a in "$@"; do printf '%s\0' "$a"; done > '`+out+`/args'`)
	return func() claudeCall {
		t.Helper()
		dir, err := os.ReadFile(filepath.Join(out, "dir"))
		if err != nil {
			t.Fatalf("claude did not run: %v", err)
		}
		args, err := os.ReadFile(filepath.Join(out, "args"))
		if err != nil {
			t.Fatalf("claude did not run: %v", err)
		}
		timeout, err := os.ReadFile(filepath.Join(out, "timeout"))
		if err != nil {
			t.Fatalf("claude did not run: %v", err)
		}
		return claudeCall{
			dir:            strings.TrimSpace(string(dir)),
			args:           strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00"),
			mcpToolTimeout: string(timeout),
		}
	}
}

func flagValue(t *testing.T, args []string, flag string) string {
	t.Helper()
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("args %q have no value for %s", args, flag)
	}
	return args[i+1]
}

func TestRunOnce_RunsClaudeInTheWorktreeWithTheFlagsToolsModelAndPrompt(t *testing.T) {
	// Given a station with the tools Edit and Bash and its own model, and a claude that records how it was run
	f := newFixture(t, "claude-sonnet-5-5")
	called := recordClaude(t)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude ran in the worktree, streaming verbose JSON, with the station's tools, model and prompt
	call := called()
	if want := filepath.Join(f.home, "worktrees", "G-1"); call.dir != want {
		t.Errorf("claude ran in %q, want %q", call.dir, want)
	}
	if got := flagValue(t, call.args, "--output-format"); got != "stream-json" {
		t.Errorf("--output-format = %q, want stream-json", got)
	}
	if !slices.Contains(call.args, "--verbose") {
		t.Errorf("args %q lack --verbose", call.args)
	}
	tools := strings.Split(flagValue(t, call.args, "--allowedTools"), ",")
	want := []string{"Read", "Grep", "Glob", "Edit", "Bash", "mcp__schematicx__report", "mcp__schematicx__finish"}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("--allowedTools (-want +got):\n%s", diff)
	}
	if got := flagValue(t, call.args, "--model"); got != "claude-sonnet-5-5" {
		t.Errorf("--model = %q, want the station's claude-sonnet-5-5", got)
	}
	prompt := "Build what the issue asks for.\n\n# Label the button\n\nThe save button has no label.\n\n## How to finish"
	if got := flagValue(t, call.args, "-p"); !strings.HasPrefix(got, prompt) {
		t.Errorf("prompt = %q, want it to start with %q", got, prompt)
	}
}

func TestRunOnce_GivesClaudeTheFactoryModelWhenTheStationHasNone(t *testing.T) {
	// Given a station without a model in a factory with the model claude-opus-5-5
	f := newFixture(t, "")
	called := recordClaude(t)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude gets the factory's model
	if got := flagValue(t, called().args, "--model"); got != "claude-opus-5-5" {
		t.Errorf("--model = %q, want the factory's claude-opus-5-5", got)
	}
}

func TestRunOnce_DoesNotStartAWorkItemThatAlreadyHasARun(t *testing.T) {
	// Given a claude that counts its runs, and G-1 already run once
	f := newFixture(t, "")
	count := filepath.Join(t.TempDir(), "count")
	fakeClaude(t, "echo run >> '"+count+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}

	// When the runner runs again
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then claude ran only once
	data, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	if runs := strings.Count(string(data), "run\n"); runs != 1 {
		t.Errorf("claude ran %d times, want 1", runs)
	}
}

func TestRunOnce_StoresTheResultsTokensOnTheRun(t *testing.T) {
	// Given a claude that calls finish and prints the recorded stream with tool calls, whose result used 1545 input and
	// 210 output tokens
	f := newFixture(t, "")
	fakeClaudeStream(t, "tools.jsonl", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds those tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.InputTokens != 1545 || d.Run.OutputTokens != 210 {
		t.Errorf("run = %+v, want 1545 input and 210 output tokens", d.Run)
	}
}

func TestRunOnce_SkipsMalformedAndUnknownLinesAndEndsTheRunDone(t *testing.T) {
	// Given a claude that calls finish and whose stream holds a non-JSON line, a cut-off line and unknown line types
	// among the others
	f := newFixture(t, "")
	fakeClaudeStream(t, "malformed.jsonl", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with the issue, the message, the tools and the done entries
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	kinds := make([]string, 0, len(d.Entries))
	for _, e := range d.Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{"issue", "message", "tools", "done"}, kinds); diff != "" {
		t.Errorf("entry kinds (-want +got):\n%s", diff)
	}
}

func entriesOfKind(t *testing.T, d store.WorkItemDetail, kind string) []map[string]string {
	t.Helper()
	var out []map[string]string
	for _, e := range d.Entries {
		if e.Kind != kind {
			continue
		}
		var data map[string]string
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
		}
		out = append(out, data)
	}
	return out
}

func TestRunOnce_EndsTheRunFailedWithTheErrorClaudePrintedWhenItExitsNonZero(t *testing.T) {
	// Given a claude that prints a blank line and boom: bad credentials to stderr and exits 3
	f := newFixture(t, "")
	fakeClaude(t, "echo >&2; echo 'boom: bad credentials' >&2; echo 'second line' >&2; exit 3")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is failed with that line as reason and a failed entry, and the worktree is gone
	d := detail(t, f.store)
	want := "boom: bad credentials"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want || !d.Run.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, want failed with %q, ended at %v", d.Run, want, now)
	}
	wantEntries := []map[string]string{{"at": "2026-12-16T09:00:00Z", "text": want}}
	if diff := cmp.Diff(wantEntries, entriesOfKind(t, d, run.KindFailed)); diff != "" {
		t.Errorf("failed entries (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(filepath.Join(f.home, "worktrees", "G-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree: %v, want it gone", err)
	}
}

func TestRunOnce_EndsTheRunFailed(t *testing.T) {
	tests := []struct {
		name   string
		stream string
		script string
		want   string
	}{
		{
			name: "WithTheExitCodeWhenClaudeExitsNonZeroSilently", stream: "success.jsonl", script: "exit 3",
			want: "claude exited with code 3",
		},
		{
			name: "WhenClaudeExitsZeroWithoutAResult", stream: "success.jsonl", script: "exit 0",
			want: "claude exited without a result",
		},
		{
			name: "WithTheFirstLineOfAnErrorResult", stream: "error_result.jsonl", script: "",
			want: "API Error: 401 invalid x-api-key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a claude that runs the case's script, then prints its stream
			f := newFixture(t, "")
			fakeClaudeStream(t, tt.stream, tt.script)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run is failed with the case's reason and holds no done entry
			d := detail(t, f.store)
			if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != tt.want {
				t.Fatalf("run = %+v, want failed with %q", d.Run, tt.want)
			}
			if done := entriesOfKind(t, d, run.KindDone); len(done) != 0 {
				t.Errorf("done entries = %v, want none", done)
			}
		})
	}
}

// alive reports whether pid is a process that has not exited; a zombie counts as exited.
func alive(t *testing.T, pid string) bool {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ps", "-o", "stat=", "-p", pid).Output()
	if err != nil {
		return false
	}
	state := strings.TrimSpace(string(out))
	return state != "" && !strings.HasPrefix(state, "Z")
}

func TestRunOnce_StopsAHangingClaudeAndItsChildrenAtTheTimeLimit(t *testing.T) {
	// Given a station with a time limit of 200ms and a claude that starts a child sleep and then sleeps itself
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = 200 * time.Millisecond
	pidFile := filepath.Join(t.TempDir(), "child")
	fakeClaude(t, "sleep 30 & echo $! > '"+pidFile+"'; exec sleep 30")

	// When the runner runs once
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run is still running 5s after a time limit of 200ms")
	}

	// Then the run is failed at the time limit and the child sleep is gone
	d := detail(t, f.store)
	want := "stopped at the time limit of 200ms"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("claude did not start its child: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, strings.TrimSpace(string(pid))) {
		if time.Now().After(deadline) {
			t.Fatalf("child sleep %s is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunOnce_StopsAHangingPostCheckoutHookAndItsChildrenAtTheTimeLimit(t *testing.T) {
	// Given a station with a time limit of 500ms, a post-checkout hook that starts a child sleep and then sleeps
	// itself, and a claude that counts its calls
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = 500 * time.Millisecond
	pidFile := filepath.Join(t.TempDir(), "child")
	hook := "#!/bin/sh\nsleep 30 & echo $! > '" + pidFile + "'\nsleep 30\n"
	hooks := filepath.Join(f.clone, ".git", "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, "echo call >> '"+calls+"'")

	// When the runner runs once
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run is still running 5s after a time limit of 500ms")
	}

	// Then the run is failed at the time limit, claude never ran and the hook's child sleep is gone
	d := detail(t, f.store)
	want := "stopped at the time limit of 500ms"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the hook did not start its child: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for alive(t, strings.TrimSpace(string(pid))) {
		if time.Now().After(deadline) {
			t.Fatalf("hook's child sleep %s is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunOnce_EndsTheRunDoneWhenRemovingTheWorktreeHangsPastItsLimit(t *testing.T) {
	// Given a worktree remove limit of 500ms, a git that hangs on worktree remove and a claude that succeeds
	f := newFixture(t, "")
	f.runner.WorktreeRemoveLimit = 500 * time.Millisecond
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	wrapper := "#!/bin/sh\nif [ \"$3\" = worktree ] && [ \"$4\" = remove ]; then sleep 30; exit 0; fi\n" +
		"exec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	fakeClaude(t, "")

	// When the runner runs once
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the run is still running 5s after a worktree remove limit of 500ms")
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Done {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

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

// runOnceWithin runs the runner once and fails the test when it has not returned within limit.
func runOnceWithin(t *testing.T, f fixture, limit time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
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
	// Given a time limit and finish grace of 1 minute and a claude that calls finish, prints the successful stream,
	// leaves a sleep holding its stdout and exits 0
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = time.Minute
	f.runner.FinishGrace = time.Minute
	fakeClaudeStream(t, "success.jsonl", "finish_ok\n"+leftoverSleep(t))

	// When the runner runs once
	runOnceWithin(t, f, 5*time.Second)

	// Then the run is done with the result's tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done || d.Run.InputTokens != 120 || d.Run.OutputTokens != 18 {
		t.Errorf("run = %+v, want done with 120 input and 18 output tokens", d.Run)
	}
}

func TestRunOnce_EndsTheRunFailedWithoutAResultWhenAChildOfASilentClaudeKeepsItsOutputOpen(t *testing.T) {
	// Given a time limit and finish grace of 1 minute and a claude that leaves a sleep holding its stdout and exits 0
	// having printed nothing
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = time.Minute
	f.runner.FinishGrace = time.Minute
	fakeClaudeScript(t, leftoverSleep(t)+"\nexit 0")

	// When the runner runs once
	runOnceWithin(t, f, 5*time.Second)

	// Then the run is failed because claude exited without a result
	d := detail(t, f.store)
	want := "claude exited without a result"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_LeavesTheRunRunningWhenShutDown(t *testing.T) {
	// Given a claude that signals it started and then hangs
	f := newFixture(t, "")
	started := filepath.Join(t.TempDir(), "started")
	fakeClaude(t, "touch '"+started+"'; exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("claude did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// When the runner's context is cancelled
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunOnce did not return after shutdown")
	}

	// Then the run is still running
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Running {
		t.Fatalf("run = %+v, want running", d.Run)
	}
}

func TestRunOnce_EndsTheRunFailedWhenAnEntryCannotBeStored(t *testing.T) {
	// Given a claude that prints the recorded successful stream and a store whose first entry write fails
	injected := errors.New("disk I/O error")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, run.Entry) (int64, error) { return 0, injected }
	})
	fakeClaude(t, "")

	// When the runner runs once
	err := f.runner.RunOnce(t.Context())

	// Then RunOnce reports the store failure and the run is failed with a last failed entry naming it
	if !errors.Is(err, injected) {
		t.Fatalf("RunOnce = %v, want it to wrap %v", err, injected)
	}
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Failed || !strings.Contains(d.Run.FailureReason, injected.Error()) {
		t.Fatalf("run = %+v, want failed with a reason containing %q", d.Run, injected)
	}
	if last := d.Entries[len(d.Entries)-1]; last.Kind != run.KindFailed {
		t.Errorf("last entry kind = %q, want %q", last.Kind, run.KindFailed)
	}
}

func TestRunOnce_StopsClaudeAndItsChildrenAtOnceWhenAnEntryCannotBeStored(t *testing.T) {
	// Given a station with a time limit of 1 minute, a store whose first entry write fails, and a claude that starts a
	// child sleep, then prints the recorded stream over and over
	injected := errors.New("disk I/O error")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, run.Entry) (int64, error) { return 0, injected }
	})
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = time.Minute
	pidFile := filepath.Join(t.TempDir(), "child")
	stream := testdataPath(t, "success.jsonl")
	fakeClaudeScript(t, "sleep 30 & echo $! > '"+pidFile+"'; while :; do cat '"+stream+"'; done")

	// When the runner runs once
	done := make(chan error, 1)
	go func() { done <- f.runner.RunOnce(t.Context()) }()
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
	// Given a claude that prints the recorded successful stream and a store that fails every entry write and end
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addRunEntry = func(context.Context, int64, run.Entry) (int64, error) {
			return 0, errors.New("disk I/O error")
		}
		fs.endRunWithEntry = func(context.Context, int64, run.Entry, run.Status, string, run.Finish, time.Time) (
			int64, int64, error,
		) {
			return 0, 0, errors.New("database is closed")
		}
	})
	fakeClaude(t, "")

	// When the runner runs once
	err := f.runner.RunOnce(t.Context())

	// Then RunOnce reports the failure and the run is still running, left for restart recovery
	if err == nil {
		t.Fatal("RunOnce = nil, want the store failure")
	}
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != run.Running {
		t.Fatalf("run = %+v, want running", d.Run)
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRun_RunsAtMostMaxWorkingClaudesAtOnceAndStartsTheNextWhenOneEnds(t *testing.T) {
	// Given three work items, max_working 2, no tick within the test, and a claude that counts the claudes running
	// beside it on start and waits for a release file
	f := newFixture(t, "")
	for issue := 8; issue <= 9; issue++ {
		_, err := f.store.InsertWorkItem(t.Context(), workitem.WorkItem{
			Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: issue, Title: "Another", Body: "More.",
			Author: "octocat", IssueCreatedAt: now.Add(-time.Hour), Station: "implement", CreatedAt: now,
		})
		if err != nil {
			t.Fatalf("insert work item: %v", err)
		}
	}
	f.runner.MaxWorking = 2
	f.runner.Interval = time.Hour
	dir := t.TempDir()
	running, counts, release := filepath.Join(dir, "running"), filepath.Join(dir, "counts"), filepath.Join(dir, "release")
	if err := os.Mkdir(running, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, "touch '"+running+"'/$$; ls '"+running+"' | wc -l >> '"+counts+"'\n"+
		"while [ ! -e '"+release+"' ]; do sleep 0.01; done; rm '"+running+"'/$$")

	// When the runner runs, and once two claudes are running they are released
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		f.runner.Run(ctx)
	}()
	defer func() {
		cancel()
		<-ran
	}()
	waitFor(t, "two claudes running and counted", func() bool {
		entries, err := os.ReadDir(running)
		if err != nil || len(entries) < 2 {
			return false
		}
		data, err := os.ReadFile(counts)
		return err == nil && len(strings.Fields(string(data))) >= 2
	})
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "three runs ended", func() bool {
		for number := 1; number <= 3; number++ {
			d, err := f.store.WorkItemDetail(t.Context(), "G", number)
			if err != nil || d.Run == nil || d.Run.Status == run.Running {
				return false
			}
		}
		return true
	})

	// Then three claudes ran, never more than two at once, and all three runs are done
	data, err := os.ReadFile(counts)
	if err != nil {
		t.Fatal(err)
	}
	seen := strings.Fields(string(data))
	if len(seen) != 3 || slices.Max(seen) != "2" {
		t.Errorf("running counts at each start = %v; want three, at most 2", seen)
	}
	for number := 1; number <= 3; number++ {
		d, err := f.store.WorkItemDetail(t.Context(), "G", number)
		if err != nil {
			t.Fatal(err)
		}
		if d.Run.Status != run.Done {
			t.Errorf("G-%d run = %+v, want done", number, d.Run)
		}
	}
}

func TestRunOnce_PublishesEachStoredEntryAndTheEndStatusWithTheirSeq(t *testing.T) {
	// Given work item G-1 with no run, a claude that prints the recorded successful stream and a subscriber to G-1
	f := newFixture(t, "")
	fakeClaude(t, "")
	f.runner.Events = &run.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the subscriber got the issue, message and done entries, then the done status, at seq 1 to 4
	type published struct {
		Seq   int64
		Kind  string
		State run.Status
	}
	var got []published
	for len(got) < 4 {
		e := <-events
		p := published{Seq: e.Seq, State: e.Status}
		if e.Entry != nil {
			p.Kind = e.Entry.Kind
		}
		got = append(got, p)
	}
	want := []published{
		{Seq: 1, Kind: run.KindIssue},
		{Seq: 2, Kind: run.KindMessage},
		{Seq: 3, Kind: run.KindDone},
		{Seq: 4, State: run.Done},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestRetry_PublishesRunningOnlyAfterTheFailedRunsEntryAndStatus(t *testing.T) {
	// Given a claude that fails, a subscriber to G-1, and a store whose first end of a run stores it, then waits
	stored, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.endRunWithEntry = func(ctx context.Context, runID int64, last run.Entry, status run.Status, reason string,
			finish run.Finish, at time.Time,
		) (int64, int64, error) {
			entrySeq, endSeq, err := fs.Store.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
			first.Do(func() {
				close(stored)
				<-release
			})
			return entrySeq, endSeq, err
		}
	})
	fakeClaudeScript(t, "echo 'claude broke' >&2; exit 1")
	f.runner.Events = &run.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()
	ran := make(chan error, 1)
	go func() { ran <- f.runner.RunOnce(t.Context()) }()
	<-stored

	// When G-1 is retried while the failed run's end is stored but not yet published
	retried := make(chan error, 1)
	go func() { retried <- f.runner.Retry(t.Context(), "G", 1) }()
	select {
	case err := <-retried:
		retried <- err
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-retried; err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the subscriber gets the failed entry, the failed status and then the running status, with rising seq
	type published struct {
		Kind  string
		State run.Status
	}
	var got []published
	var lastSeq int64
	for len(got) == 0 || got[len(got)-1].State != run.Running {
		e := <-events
		if e.Seq <= lastSeq {
			t.Errorf("seq %d after seq %d, want strictly rising", e.Seq, lastSeq)
		}
		lastSeq = e.Seq
		p := published{State: e.Status}
		if e.Entry != nil {
			p.Kind = e.Entry.Kind
		}
		got = append(got, p)
	}
	want := []published{{Kind: run.KindIssue}, {Kind: run.KindFailed}, {State: run.Failed}, {State: run.Running}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

// failFirstClaude puts a claude first on PATH that exits 1 on its first call and prints the recorded successful
// stream on every later one, counting its calls in a file.
func failFirstClaude(t *testing.T) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, "echo call >> '"+calls+"'\nif [ \"$(wc -l < '"+calls+"')\" -eq 1 ]; then echo 'first call fails' >&2; "+
		"exit 1; fi")
}

func TestRetry_RunsAFailedWorkItemAgainAsANewRunThatEndsDone(t *testing.T) {
	// Given G-1 whose first run failed, with a claude that fails only on its first call
	f := newFixture(t, "")
	failFirstClaude(t)
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detail(t, f.store)

	// When retrying G-1 and running once more
	if err := f.runner.Retry(t.Context(), "g", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then G-1's latest run is a new one, done, with only its own issue, message and done entries
	d := detail(t, f.store)
	if failed.Run.Status != run.Failed || d.Run.ID == failed.Run.ID || d.Run.Status != run.Done {
		t.Fatalf("runs = %+v then %+v, want failed then a new done run", failed.Run, d.Run)
	}
	kinds := make([]string, 0, len(d.Entries))
	for _, e := range d.Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{run.KindIssue, run.KindMessage, run.KindDone}, kinds); diff != "" {
		t.Errorf("entry kinds (-want +got):\n%s", diff)
	}
}

func TestRetry_PublishesTheRunningStatusAtAHigherSeq(t *testing.T) {
	// Given G-1 whose run failed, and a subscriber to G-1
	f := newFixture(t, "")
	fakeClaude(t, "exit 1")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store).Seq
	f.runner.Events = &run.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()

	// When retrying G-1
	if err := f.runner.Retry(t.Context(), "G", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// Then the subscriber gets the running status at the stored seq, above the seq before
	e := <-events
	after := detail(t, f.store).Seq
	if e.Entry != nil || e.Status != run.Running || e.Seq != after || after <= before {
		t.Errorf("event %+v with stored seq %d, want running status at a seq above %d", e, after, before)
	}
}

func TestRetry_RefusesAWorkItemWhoseLatestRunIsDoneAndStartsNothing(t *testing.T) {
	// Given G-1 whose run ended done
	f := newFixture(t, "")
	fakeClaude(t, "")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store)

	// When retrying G-1
	err := f.runner.Retry(t.Context(), "G", 1)

	// Then it answers ErrNotRetryable and G-1 keeps its done run at the same seq
	if !errors.Is(err, run.ErrNotRetryable) {
		t.Errorf("Retry = %v, want ErrNotRetryable", err)
	}
	if d := detail(t, f.store); d.Run.ID != before.Run.ID || d.Run.Status != run.Done || d.Seq != before.Seq {
		t.Errorf("G-1 = %+v at seq %d, want run %d done at seq %d", d.Run, d.Seq, before.Run.ID, before.Seq)
	}
}

// fakeClaudeScript puts a claude first on PATH that runs script, which can call finish through the run's MCP endpoint
// as fakeClaudeHeader says.
func fakeClaudeScript(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\n" + fakeClaudeHeader(t) + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func testdataPath(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunOnce_RefusesABranchOfItsNameThatItDidNotMakeWithoutStartingClaude(t *testing.T) {
	// Given a clone that already has a branch schematicx/G-1 holding a commit its HEAD lacks, and a claude that counts
	// its calls
	f := newFixture(t, "")
	gitIn(t, f.clone, "checkout", "--quiet", "-b", "schematicx/G-1")
	gitIn(t, f.clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "someone else's work")
	theirs := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "HEAD"))
	gitIn(t, f.clone, "checkout", "--quiet", "-")
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaudeScript(t, "echo call >> '"+calls+"'\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner runs G-1's first run
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed on the worktree, claude never ran and the branch still holds its commit
	d := detail(t, f.store)
	if d.Run.Status != run.Failed || !strings.HasPrefix(d.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("run = %+v, want failed adding the worktree", d.Run)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
	if tip := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "schematicx/G-1")); tip != theirs {
		t.Errorf("schematicx/G-1 = %s, want its own commit %s", tip, theirs)
	}
}

func TestRetry_GoesOnFromTheCommitOfTheFailedRun(t *testing.T) {
	// Given G-1 whose first run committed on its branch and then failed, with a claude that notes the commit it starts
	// on when called again
	f := newFixture(t, "")
	dir := t.TempDir()
	calls, first, second := filepath.Join(dir, "calls"), filepath.Join(dir, "first"), filepath.Join(dir, "second")
	fakeClaudeScript(t, "echo call >> '"+calls+"'\n"+
		"if [ \"$(wc -l < '"+calls+"')\" -eq 1 ]; then\n"+
		"  git -c user.name=test -c user.email=test commit --quiet --allow-empty -m 'first run'\n"+
		"  git rev-parse HEAD > '"+first+"'; exit 1\nfi\n"+
		"git rev-parse HEAD > '"+second+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}

	// When retrying G-1 and running once more
	if err := f.runner.Retry(t.Context(), "g", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the retry started on the first run's commit and ended done
	committed, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read the first run's commit: %v", err)
	}
	seen, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read the commit the retry saw: %v", err)
	}
	if strings.TrimSpace(string(seen)) != strings.TrimSpace(string(committed)) {
		t.Errorf("retry started on %s, want the first run's commit %s", seen, committed)
	}
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRunOnce_StoresAndPublishesOnlyTheFailureWhenClaudeExitsNonZeroAfterAResult(t *testing.T) {
	// Given work item G-1, a subscriber to it and a claude that prints the successful stream, then exits 3
	f := newFixture(t, "")
	fakeClaudeScript(t, "cat '"+testdataPath(t, "success.jsonl")+"'\nexit 3")
	f.runner.Events = &run.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the stored entries and the published events end with the failure alone, at distinct seq
	var kinds []string
	for _, e := range detail(t, f.store).Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{run.KindIssue, run.KindMessage, run.KindFailed}, kinds); diff != "" {
		t.Errorf("stored entries (-want +got):\n%s", diff)
	}
	type published struct {
		Seq   int64
		Kind  string
		State run.Status
	}
	var got []published
	for len(got) < 4 {
		e := <-events
		p := published{Seq: e.Seq, State: e.Status}
		if e.Entry != nil {
			p.Kind = e.Entry.Kind
		}
		got = append(got, p)
	}
	want := []published{
		{Seq: 1, Kind: run.KindIssue},
		{Seq: 2, Kind: run.KindMessage},
		{Seq: 3, Kind: run.KindFailed},
		{Seq: 4, State: run.Failed},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestRunOnce_SkipsALineOverTheLimitAndKeepsTheResultAfterIt(t *testing.T) {
	// Given a claude that prints a line of 11 MiB, then the recorded successful stream
	f := newFixture(t, "")
	fakeClaudeScript(t, "finish_ok\nhead -c 11534336 /dev/zero | tr '\\0' a\necho\ncat '"+
		testdataPath(t, "success.jsonl")+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with the result's tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done || d.Run.InputTokens != 120 || d.Run.OutputTokens != 18 {
		t.Errorf("run = %+v, want done with 120 input and 18 output tokens", d.Run)
	}
}

func TestRunOnce_StoresALaterToolCallWhenAnEarlierOnesResultWasOverTheLimit(t *testing.T) {
	// Given a claude whose first tool result is padded past 10 MiB and whose second tool call ends normally
	f := newFixture(t, "")
	fakeClaudeScript(t, "finish_ok\n"+
		`echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"Read","input":{"file_path":"a.go"}}]}}'`+"\n"+
		`printf '%s' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"'`+"\n"+
		"head -c 11534336 /dev/zero | tr '\\0' a\n"+
		`echo '"}]}}'`+"\n"+
		`echo '{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"b","name":"Read","input":{"file_path":"b.go"}}]}}'`+"\n"+
		`echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"package b"}]}}'`+"\n"+
		"cat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done and its only tools entry is the second call's
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done {
		t.Fatalf("run = %+v, want done", d.Run)
	}
	var tools []run.ToolsData
	for _, e := range d.Entries {
		if e.Kind != run.KindTools {
			continue
		}
		var data run.ToolsData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
		}
		tools = append(tools, data)
	}
	want := []run.ToolsData{{Tools: []run.ToolCall{{Name: "Read", Arg: "b.go", Detail: "package b", State: run.ToolOK}}}}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools entries (-want +got):\n%s", diff)
	}
}

// failingPostCheckoutHook installs a post-checkout hook in f's clone that exits 1 while the returned flag file exists.
func failingPostCheckoutHook(t *testing.T, f fixture) string {
	t.Helper()
	flag := filepath.Join(t.TempDir(), "fail")
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	hook := "#!/bin/sh\nif [ -e '" + flag + "' ]; then echo 'hook refuses' >&2; exit 1; fi\n"
	hooks := filepath.Join(f.clone, ".git", "hooks")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	return flag
}

func branchExists(t *testing.T, clone, branch string) bool {
	t.Helper()
	err := exec.CommandContext(t.Context(), "git", "-C", clone, "rev-parse", "--verify", "--quiet",
		"refs/heads/"+branch).Run()
	return err == nil
}

func TestRunOnce_RemovesTheWorktreeAndNewBranchAFailedAddLeftSoARetryEndsDone(t *testing.T) {
	// Given G-1 whose first run failed on a post-checkout hook that exits 1
	f := newFixture(t, "")
	flag := failingPostCheckoutHook(t, f)
	fakeClaude(t, "true")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detail(t, f.store)
	_, folderErr := os.Stat(filepath.Join(f.home, "worktrees", "G-1"))
	branchLeft := branchExists(t, f.clone, "schematicx/G-1")

	// When the hook is fixed and G-1 is retried and run once more
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	if err := f.runner.Retry(t.Context(), "g", 1); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the first run failed adding the worktree and left neither folder nor branch, and the new run is done
	if failed.Run.Status != run.Failed ||
		!strings.HasPrefix(failed.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("first run = %+v, want failed adding the worktree", failed.Run)
	}
	if !errors.Is(folderErr, fs.ErrNotExist) {
		t.Errorf("worktree folder after the failed add: %v, want it gone", folderErr)
	}
	if branchLeft {
		t.Error("branch schematicx/G-1 is still there after the failed add")
	}
	d := detail(t, f.store)
	if d.Run.ID == failed.Run.ID || d.Run.Status != run.Done {
		t.Errorf("latest run = %+v, want a new done run", d.Run)
	}
}

func TestRunOnce_KeepsABranchThatExistedBeforeAFailedAdd(t *testing.T) {
	// Given a branch schematicx/G-1 someone else made with its own commit, and a post-checkout hook that exits 1
	f := newFixture(t, "")
	gitIn(t, f.clone, "checkout", "--quiet", "-b", "schematicx/G-1")
	gitIn(t, f.clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "someone else's work")
	theirs := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "HEAD"))
	gitIn(t, f.clone, "checkout", "--quiet", "-")
	failingPostCheckoutHook(t, f)
	fakeClaude(t, "true")

	// When the runner runs G-1's first run
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed and the branch still points at its own commit
	d := detail(t, f.store)
	if d.Run.Status != run.Failed {
		t.Errorf("run = %+v, want failed", d.Run)
	}
	if tip := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "schematicx/G-1")); tip != theirs {
		t.Errorf("schematicx/G-1 = %s, want its own commit %s", tip, theirs)
	}
}
