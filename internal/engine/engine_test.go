package engine_test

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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
)

var now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

type fixture struct {
	store  *sqlite.Store
	engine *engine.Engine
	clone  string
	// personClone is the clone that path in config.yaml names, which the runner's clone takes its git identity from.
	personClone string
	home        string
	dbPath      string
	// origin is acme/widgets' stand-in GitHub, a bare repo the gateway reaches as its place on GitHub.
	origin  string
	gateway *testGateway
	// stopJobs stops the runner taking engine's jobs; it does nothing without one or once stopped.
	stopJobs func()
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// cloneWithOrigin makes a clone with one commit on main, which a bare origin in t.TempDir() also has as its main.
func cloneWithOrigin(t *testing.T) (clone, origin string) {
	t.Helper()
	origin = t.TempDir()
	gitIn(t, origin, "init", "--quiet", "--bare", "--initial-branch=main")
	clone = t.TempDir()
	gitIn(t, clone, "init", "--quiet", "--initial-branch=main")
	gitIn(t, clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init")
	gitIn(t, clone, "remote", "add", "origin", origin)
	gitIn(t, clone, "push", "--quiet", "-u", "origin", "main")
	return clone, origin
}

// runnerClone makes the runner's own clone of repo in work, a git clone of its URL, and gives its folder.
func runnerClone(t *testing.T, work *runner.Work, repo string) string {
	t.Helper()
	clone, ok := work.ClonePath(repo)
	if !ok {
		t.Fatalf("no clone path for %s", repo)
	}
	var url string
	for _, c := range work.Clones {
		if strings.EqualFold(c.Repo, repo) {
			url = c.URL
		}
	}
	if err := os.MkdirAll(filepath.Dir(clone), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, filepath.Dir(clone), "-c", "http.extraHeader=Authorization: "+work.Authorization, "clone", "--quiet",
		url, clone)
	return clone
}

// gitAsRunner runs git in f's runner clone with args, sending the runner's own key to the gateway.
func gitAsRunner(t *testing.T, f fixture, args ...string) string {
	t.Helper()
	return gitIn(t, f.clone, append([]string{"-c", "http.extraHeader=Authorization: " + workOf(t, f.engine).Authorization},
		args...)...)
}

// branch is the name of G-1's branch in the fixture, from its title "Label the button".
const branch = "schematicx/G-1-label-the-button"

// newFixture makes a clone of acme/widgets with one commit, a migrated store holding work item G-1 at station
// implement, and an engine for a factory gizmo whose implement station leads to end and has its own model when
// stationModel is set. The engine's MCP endpoints are served by the real router.
func newFixture(t *testing.T, stationModel string) fixture {
	t.Helper()
	return newFixtureWithBody(t, stationModel, "The save button has no label.")
}

// newFixtureWithBody is newFixture with body as G-1's issue body.
func newFixtureWithBody(t *testing.T, stationModel, body string) fixture {
	t.Helper()
	return newFixtureWithStore(t, stationModel, body, nil)
}

// newFaultFixture is newFixture with the engine's store wrapped in a faultStore that faults sets up. The wrapper is in
// place before the MCP server starts, as the server reads the engine's store from its own goroutines.
func newFaultFixture(t *testing.T, faults func(*faultStore)) fixture {
	t.Helper()
	return newFixtureWithStore(t, "", "The save button has no label.", func(s *sqlite.Store) engine.Store {
		fs := &faultStore{Store: s}
		faults(fs)
		return fs
	})
}

// newFixtureWithStore is newFixtureWithBody with the engine's store made by wrap from the real one; nil uses it as is.
func newFixtureWithStore(t *testing.T, stationModel, body string, wrap func(*sqlite.Store) engine.Store) fixture {
	t.Helper()
	return newFixtureForItem(t, stationModel, issueItem(7, body), wrap)
}

// issueItem is a work item at the station implement from issue number of acme/widgets, with body as its issue body.
func issueItem(number int, body string) factory.WorkItem {
	return factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: number, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title:   "Label the button",
		Body:    body,
		Station: "implement", CreatedAt: now.Add(-time.Minute),
	}
}

// newFixtureForItem is newFixtureWithStore with item stored as G-1.
func newFixtureForItem(t *testing.T, stationModel string, item factory.WorkItem, wrap func(*sqlite.Store) engine.Store,
) fixture {
	t.Helper()
	f := newFixtureWithoutRunner(t, stationModel, item, wrap)
	f.stopJobs = runJobs(t, f.engine, config.DefaultMaxWorking)
	return f
}

// newFixtureWithoutRunner is newFixtureForItem with no runner taking the engine's turns.
func newFixtureWithoutRunner(t *testing.T, stationModel string, item factory.WorkItem,
	wrap func(*sqlite.Store) engine.Store,
) fixture {
	t.Helper()
	return newFixtureWithoutRunnerKeyed(t, stationModel, item, wrap, true)
}

// newSeparateProgramsFixture is newFixture shaped like `runner start` beside the engine: the runner holds no key of its
// own for the gateway, so its fetches that no run makes need a key the engine hands it.
func newSeparateProgramsFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixtureWithoutRunnerKeyed(t, "", issueItem(7, "The save button has no label."), nil, false)
	f.stopJobs = runJobs(t, f.engine, config.DefaultMaxWorking)
	return f
}

// newFixtureWithoutRunnerKeyed is newFixtureWithoutRunner whose runner holds the gateway's RunnerAuthorization when
// runnerKey is set, as under `schematicx start`, and no key of its own otherwise; its clone is made with it either way.
func newFixtureWithoutRunnerKeyed(t *testing.T, stationModel string, item factory.WorkItem,
	wrap func(*sqlite.Store) engine.Store, runnerKey bool,
) fixture {
	t.Helper()
	old, origin := cloneWithOrigin(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dbPath := sqlitetest.Path(t)
	s, err := sqlite.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.InsertWorkItem(t.Context(), item); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	def := factory.Definition{Factories: []factory.Factory{{
		Key: "gizmo", Letter: "G", Model: "claude-opus-5-5",
		Stations: []factory.Station{{
			Name:     "implement",
			StartsOn: factory.StartsOn{Label: "ready"},
			Tools:    []factory.Tool{{Name: "Edit"}, {Name: "Bash"}},
			Next:     factory.Next{Station: factory.End},
			Model:    stationModel,
			Prompt:   "Build what the issue asks for.",
		}},
	}}}
	var runStore engine.Store = s
	if wrap != nil {
		runStore = wrap(s)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clock := func() time.Time { return now }
	gw := newTestGateway(t, home)
	work := localWork(home, logger, clock, gw.clone("Acme/Widgets", origin, old))
	work.Authorization = gw.RunnerAuthorization()
	clone := runnerClone(t, work, "Acme/Widgets")
	if !runnerKey {
		work.Authorization = ""
	}
	eng := &engine.Engine{
		Remote:     gw,
		Repos:      work.Repos(),
		Store:      runStore,
		Definition: definition.Fixed(def),
		Logger:     logger,
		Now:        clock,
	}
	setWork(t, eng, work)
	serveMCP(t, s, eng)
	t.Cleanup(eng.StopMeasures)
	return fixture{
		store: s, engine: eng, clone: clone, personClone: old, home: home, dbPath: dbPath, origin: origin, gateway: gw,
		stopJobs: func() {},
	}
}

// fakeClaude makes eng's claude a script that runs script, then calls finish with fakeclaude.OKFinishArgs and prints
// the recorded successful stream.
func fakeClaude(t *testing.T, eng *engine.Engine, script string) {
	t.Helper()
	fakeClaudeStream(t, eng, "success.jsonl", script+"\nfinish_ok")
}

// fakeClaudeStream makes eng's claude a script that runs script, then prints the recorded stream testdata/name.
func fakeClaudeStream(t *testing.T, eng *engine.Engine, name, script string) {
	t.Helper()
	fakeClaudeScript(t, eng, script+"\ncat '"+testdataPath(t, name)+"'")
}

func detail(t *testing.T, s *sqlite.Store) sqlite.WorkItemDetail {
	t.Helper()
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	return d
}

func TestRunOnce_RunsTheClaudeOnPATHWithoutAClaudeCommand(t *testing.T) {
	// Given G-1, no ClaudeCommand, and a claude first on PATH that calls finish and prints the recorded successful stream
	f := newFixture(t, "")
	claude := writeFakeClaude(t, "finish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")
	t.Setenv("PATH", filepath.Dir(claude)+string(os.PathListSeparator)+os.Getenv("PATH"))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	if d := detail(t, f.store); d.Run == nil || d.Run.Status != factory.RunDone {
		t.Errorf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_EndsTheRunDoneWithTheIssueMessageAndDoneEntriesInOrder(t *testing.T) {
	t.Parallel()

	// Given work item G-1 with no run and a claude that calls finish and prints the recorded successful stream
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done and holds the issue, the assistant's text and finish's summary with its Next line and exit,
	// in order
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone || !d.Run.EndedAt.Equal(now) {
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
			"at": "2026-12-16T09:00:00Z", "text": "The button gets the label Save.\nNext: **End**", "next": "end",
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}

func TestRunOnce_RemovesTheWorktreeAndKeepsTheBranch(t *testing.T) {
	t.Parallel()

	// Given work item G-1 with no run and a claude that prints the recorded successful stream
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the worktree folder is gone and the clone has the branch the branch
	if _, err := os.Stat(filepath.Join(f.home, "checkouts", "G-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree: %v, want it gone", err)
	}
	gitIn(t, f.clone, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
}

type claudeCall struct {
	dir    string
	args   []string
	prompt string
	// mcpToolTimeout is the MCP_TOOL_TIMEOUT claude was started with.
	mcpToolTimeout string
}

// recordClaude puts a claude on PATH that writes its working dir, arguments, stdin and MCP_TOOL_TIMEOUT to files and
// returns a reader of them.
func recordClaude(t *testing.T, eng *engine.Engine) func() claudeCall {
	t.Helper()
	out := t.TempDir()
	fakeClaude(t, eng, `pwd -P > '`+out+`/dir'
printf '%s' "$MCP_TOOL_TIMEOUT" > '`+out+`/timeout'
printf '%s' "$prompt" > '`+out+`/prompt'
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
			prompt:         readFile(t, filepath.Join(out, "prompt")),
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
	t.Parallel()

	// Given a station with the tools Edit and Bash and its own model, and a claude that records how it was run
	f := newFixture(t, "claude-sonnet-5-5")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude ran in the worktree, streaming verbose JSON, with the station's tools, model and prompt
	call := called()
	if want := filepath.Join(f.home, "checkouts", "G-1"); call.dir != want {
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
	if got := call.prompt; !strings.HasPrefix(got, prompt) {
		t.Errorf("prompt = %q, want it to start with %q", got, prompt)
	}
}

func TestRunOnce_GivesClaudeTheFactoryModelWhenTheStationHasNone(t *testing.T) {
	t.Parallel()

	// Given a station without a model in a factory with the model claude-opus-5-5
	f := newFixture(t, "")
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude gets the factory's model
	if got := flagValue(t, called().args, "--model"); got != "claude-opus-5-5" {
		t.Errorf("--model = %q, want the factory's claude-opus-5-5", got)
	}
}

func TestRunOnce_DoesNotStartAWorkItemThatAlreadyHasARun(t *testing.T) {
	t.Parallel()

	// Given a claude that counts its runs, and G-1 already run once
	f := newFixture(t, "")
	count := filepath.Join(t.TempDir(), "count")
	fakeClaude(t, f.engine, "echo run >> '"+count+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}

	// When the engine runs again
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	t.Parallel()

	// Given a claude that calls finish and prints the recorded stream with tool calls, whose result used 1200 input and
	// 210 output tokens
	f := newFixture(t, "")
	fakeClaudeStream(t, f.engine, "tools.jsonl", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds those tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.InputTokens != 1200 || d.Run.OutputTokens != 210 {
		t.Errorf("run = %+v, want 1200 input and 210 output tokens", d.Run)
	}
}

func TestRunOnce_SkipsMalformedAndUnknownLinesAndEndsTheRunDone(t *testing.T) {
	t.Parallel()

	// Given a claude that calls finish and whose stream holds a non-JSON line, a cut-off line and unknown line types
	// among the others
	f := newFixture(t, "")
	fakeClaudeStream(t, f.engine, "malformed.jsonl", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with the issue, the message, the tools and the done entries
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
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

func entriesOfKind(t *testing.T, d sqlite.WorkItemDetail, kind string) []map[string]string {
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
	t.Parallel()

	// Given a claude that prints a blank line and boom: bad credentials to stderr and exits 3
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "echo >&2; echo 'boom: bad credentials' >&2; echo 'second line' >&2; exit 3")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is failed with that line as reason and a failed entry, and the worktree is gone
	d := detail(t, f.store)
	want := "boom: bad credentials"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want || !d.Run.EndedAt.Equal(now) {
		t.Fatalf("run = %+v, want failed with %q, ended at %v", d.Run, want, now)
	}
	wantEntries := []map[string]string{{"at": "2026-12-16T09:00:00Z", "text": want}}
	if diff := cmp.Diff(wantEntries, entriesOfKind(t, d, factory.KindFailed)); diff != "" {
		t.Errorf("failed entries (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(filepath.Join(f.home, "checkouts", "G-1")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat worktree: %v, want it gone", err)
	}
}

func TestRunOnce_EndsTheRunFailed(t *testing.T) {
	t.Parallel()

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
			fakeClaudeStream(t, f.engine, tt.stream, tt.script)

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the run is failed with the case's reason and holds no done entry
			d := detail(t, f.store)
			if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != tt.want {
				t.Fatalf("run = %+v, want failed with %q", d.Run, tt.want)
			}
			if done := entriesOfKind(t, d, factory.KindDone); len(done) != 0 {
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
	t.Parallel()

	// Given a station with a time limit of 3s and a claude that starts a child sleep and then sleeps itself
	f := newFixture(t, "")
	// The limit counts from before the worktree is added; on a loaded machine claude starts its child after over 1s.
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 3 * time.Second
	pidFile := filepath.Join(t.TempDir(), "child")
	fakeClaude(t, f.engine, "sleep 30 & echo $! > '"+pidFile+"'; exec sleep 30")

	// When the engine runs once
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still running 10s after a time limit of 3s")
	}

	// Then the run is failed at the time limit and the child sleep is gone
	d := detail(t, f.store)
	want := "stopped at the time limit of 3s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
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

func TestRunOnce_LeavesTheRunRunningWhenShutDown(t *testing.T) {
	t.Parallel()

	// Given a claude that signals it started and then hangs
	f := newFixture(t, "")
	started := filepath.Join(t.TempDir(), "started")
	fakeClaude(t, f.engine, "touch '"+started+"'; exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.engine.RunOnce(ctx) }()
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

	// When the engine's context is cancelled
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
	if d.Run == nil || d.Run.Status != factory.RunRunning {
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

func TestRun_RunsAtMostTheRunnersPlacesClaudesAtOnceAndStartsTheNextWhenOneEnds(t *testing.T) {
	t.Parallel()

	// Given three work items, one runner of 2 places, no tick within the test, and a claude that counts the claudes running
	// beside it on start and waits for a release file
	f := newFixture(t, "")
	for issue := 8; issue <= 9; issue++ {
		_, err := f.store.InsertWorkItem(t.Context(), factory.WorkItem{
			Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
			Ticket: github.Ticket("acme/widgets", github.Issue{
				Number: issue, Author: "octocat", CreatedAt: now.Add(-time.Hour),
			}, factory.InProgress),
			Title: "Another", Body: "More.",
			Station: "implement", CreatedAt: now,
		})
		if err != nil {
			t.Fatalf("insert work item: %v", err)
		}
	}
	f.setPlaces(t, 2)
	f.engine.Interval = time.Hour
	dir := t.TempDir()
	running, counts, release := filepath.Join(dir, "running"), filepath.Join(dir, "counts"), filepath.Join(dir, "release")
	if err := os.Mkdir(running, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, f.engine, "touch '"+running+"'/$$; ls '"+running+"' | wc -l >> '"+counts+"'\n"+
		"while [ ! -e '"+release+"' ]; do sleep 0.01; done; rm '"+running+"'/$$")

	// When the engine runs, and once two claudes are running they are released
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		f.engine.Run(ctx)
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
			if err != nil || d.Run == nil || d.Run.Status == factory.RunRunning {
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
		if d.Run.Status != factory.RunDone {
			t.Errorf("G-%d run = %+v, want done", number, d.Run)
		}
	}
}

func TestRunOnce_PublishesEachStoredEntryAndTheEndStatusWithTheirSeq(t *testing.T) {
	t.Parallel()

	// Given work item G-1 with no run, a claude that prints the recorded successful stream and a subscriber to G-1
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the subscriber got the issue, message and done entries, then the done status, at seq 1 to 4
	type published struct {
		Seq   int64
		Kind  string
		State factory.Status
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
		{Seq: 1, Kind: factory.KindIssue},
		{Seq: 2, Kind: factory.KindMessage},
		{Seq: 3, Kind: factory.KindDone},
		{Seq: 4, State: factory.RunDone},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestRetry_PublishesRunningOnlyAfterTheFailedRunsEntryAndStatus(t *testing.T) {
	t.Parallel()

	// Given a claude that fails, a subscriber to G-1, and a store whose first end of a run stores it, then waits
	stored, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.endRunWithEntry = func(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
			finish factory.Finish, at time.Time,
		) (int64, int64, error) {
			entrySeq, endSeq, err := fs.Store.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
			first.Do(func() {
				close(stored)
				<-release
			})
			return entrySeq, endSeq, err
		}
	})
	fakeClaudeScript(t, f.engine, "echo 'claude broke' >&2; exit 1")
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	<-stored

	// When G-1 is retried while the failed run's end is stored but not yet published
	retried := make(chan error, 1)
	go func() { retried <- f.engine.Retry(t.Context(), "G", 1, "", nil) }()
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
		State factory.Status
	}
	var got []published
	var lastSeq int64
	for len(got) == 0 || got[len(got)-1].State != factory.RunRunning {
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
	want := []published{{Kind: factory.KindIssue}, {Kind: factory.KindFailed}, {State: factory.RunFailed}, {State: factory.RunRunning}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

// failFirstClaude puts a claude first on PATH that exits 1 on its first call and prints the recorded successful
// stream on every later one, counting its calls in a file.
func failFirstClaude(t *testing.T, eng *engine.Engine) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaude(t, eng, "echo call >> '"+calls+"'\nif [ \"$(wc -l < '"+calls+"')\" -eq 1 ]; then echo 'first call fails' >&2; "+
		"exit 1; fi")
}

func TestRetry_RunsAFailedWorkItemAgainAsANewRunThatEndsDone(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, with a claude that fails only on its first call
	f := newFixture(t, "")
	failFirstClaude(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detail(t, f.store)

	// When retrying G-1 and running once more
	if err := f.engine.Retry(t.Context(), "g", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then G-1's latest run is a new one, done, with only its own issue, message and done entries
	d := detail(t, f.store)
	if failed.Run.Status != factory.RunFailed || d.Run.ID == failed.Run.ID || d.Run.Status != factory.RunDone {
		t.Fatalf("runs = %+v then %+v, want failed then a new done run", failed.Run, d.Run)
	}
	kinds := make([]string, 0, len(d.Entries))
	for _, e := range d.Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{factory.KindIssue, factory.KindMessage, factory.KindDone}, kinds); diff != "" {
		t.Errorf("entry kinds (-want +got):\n%s", diff)
	}
}

func TestRetry_PublishesTheRunningStatusAtAHigherSeq(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed, and a subscriber to G-1
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "exit 1")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store).Seq
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When retrying G-1
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// Then the subscriber gets the running status at the stored seq, above the seq before
	e := <-events
	after := detail(t, f.store).Seq
	if e.Entry != nil || e.Status != factory.RunRunning || e.Seq != after || after <= before {
		t.Errorf("event %+v with stored seq %d, want running status at a seq above %d", e, after, before)
	}
}

func TestRetry_RefusesAWorkItemWhoseLatestRunIsDoneAndStartsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run ended done
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detail(t, f.store)

	// When retrying G-1
	err := f.engine.Retry(t.Context(), "G", 1, "", nil)

	// Then it answers ErrNotRetryable and G-1 keeps its done run at the same seq
	if !errors.Is(err, engine.ErrNotRetryable) {
		t.Errorf("Retry = %v, want ErrNotRetryable", err)
	}
	if d := detail(t, f.store); d.Run.ID != before.Run.ID || d.Run.Status != factory.RunDone || d.Seq != before.Seq {
		t.Errorf("G-1 = %+v at seq %d, want run %d done at seq %d", d.Run, d.Seq, before.Run.ID, before.Seq)
	}
}

// fakeClaudeScript makes eng's claude a script that runs script, which can call finish through the run's MCP endpoint
// as fakeClaudeHeader says.
func fakeClaudeScript(t *testing.T, eng *engine.Engine, script string) {
	t.Helper()
	workOf(t, eng).ClaudeCommand = writeFakeClaude(t, script)
}

// writeFakeClaude writes a fake claude running script into a new directory and returns its path.
func writeFakeClaude(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, path, "#!/bin/sh\n"+fakeClaudeHeader(t)+script+"\n")
	return path
}

func testdataPath(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "engine", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunOnce_RefusesABranchOfItsNameThatItDidNotMakeWithoutStartingClaude(t *testing.T) {
	t.Parallel()

	// Given a clone that already has a branch the branch holding a commit its HEAD lacks, and a claude that counts
	// its calls
	f := newFixture(t, "")
	gitIn(t, f.clone, "checkout", "--quiet", "-b", branch)
	gitIn(t, f.clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty",
		"-m", "someone else's work")
	theirs := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", "HEAD"))
	gitIn(t, f.clone, "checkout", "--quiet", "-")
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaudeScript(t, f.engine, "echo call >> '"+calls+"'\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine runs G-1's first run
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed on the worktree, claude never ran and the branch still holds its commit
	d := detail(t, f.store)
	if d.Run.Status != factory.RunFailed || !strings.HasPrefix(d.Run.FailureReason, "Could not add a git worktree for G-1") {
		t.Errorf("run = %+v, want failed adding the worktree", d.Run)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
	}
	if tip := strings.TrimSpace(gitIn(t, f.clone, "rev-parse", branch)); tip != theirs {
		t.Errorf("the branch = %s, want its own commit %s", tip, theirs)
	}
}

func TestRetry_GoesOnFromTheCommitOfTheFailedRun(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run committed on its branch and then failed, with a claude that notes the commit it starts
	// on when called again
	f := newFixture(t, "")
	dir := t.TempDir()
	calls, first, second := filepath.Join(dir, "calls"), filepath.Join(dir, "first"), filepath.Join(dir, "second")
	fakeClaudeScript(t, f.engine, "echo call >> '"+calls+"'\n"+
		"if [ \"$(wc -l < '"+calls+"')\" -eq 1 ]; then\n"+
		"  git -c user.name=test -c user.email=test commit --quiet --allow-empty -m 'first run'\n"+
		"  git rev-parse HEAD > '"+first+"'; exit 1\nfi\n"+
		"git rev-parse HEAD > '"+second+"'\nfinish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}

	// When retrying G-1 and running once more
	if err := f.engine.Retry(t.Context(), "g", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("retry run = %+v, want done", d.Run)
	}
}

func TestRunOnce_StoresAndPublishesOnlyTheFailureWhenClaudeExitsNonZeroAfterAResult(t *testing.T) {
	t.Parallel()

	// Given work item G-1, a subscriber to it and a claude that prints the successful stream, then exits 3
	f := newFixture(t, "")
	fakeClaudeScript(t, f.engine, "cat '"+testdataPath(t, "success.jsonl")+"'\nexit 3")
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the stored entries and the published events end with the failure alone, at distinct seq
	var kinds []string
	for _, e := range detail(t, f.store).Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{factory.KindIssue, factory.KindMessage, factory.KindFailed}, kinds); diff != "" {
		t.Errorf("stored entries (-want +got):\n%s", diff)
	}
	type published struct {
		Seq   int64
		Kind  string
		State factory.Status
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
		{Seq: 1, Kind: factory.KindIssue},
		{Seq: 2, Kind: factory.KindMessage},
		{Seq: 3, Kind: factory.KindFailed},
		{Seq: 4, State: factory.RunFailed},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}

func TestRunOnce_SkipsALineOverTheLimitAndKeepsTheResultAfterIt(t *testing.T) {
	t.Parallel()

	// Given a claude that prints a line of 11 MiB, then the recorded successful stream
	f := newFixture(t, "")
	fakeClaudeScript(t, f.engine, "finish_ok\nhead -c 11534336 /dev/zero | tr '\\0' a\necho\ncat '"+
		testdataPath(t, "success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with the result's tokens
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone || d.Run.InputTokens != 120 || d.Run.OutputTokens != 18 {
		t.Errorf("run = %+v, want done with 120 input and 18 output tokens", d.Run)
	}
}
