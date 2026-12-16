package run_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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
	runner := &run.Runner{
		Store:      s,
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

// mcpServerURL is the URL of the one server named schematicx in the --mcp-config of args.
func mcpServerURL(t *testing.T, args []string) string {
	t.Helper()
	var config struct {
		MCPServers map[string]struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(flagValue(t, args, "--mcp-config")), &config); err != nil {
		t.Fatalf("--mcp-config: %v", err)
	}
	server, ok := config.MCPServers["schematicx"]
	if len(config.MCPServers) != 1 || !ok || server.Type != "http" {
		t.Fatalf("--mcp-config servers = %+v, want one http server schematicx", config.MCPServers)
	}
	return server.URL
}

func TestRunOnce_PointsClaudeAtTheRunsOwnMCPEndpointOnly(t *testing.T) {
	// Given a runner whose server listens at its Listen address, and a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude gets one MCP server at the listen address with a long token in its path, and no other servers
	args := called().args
	base := "http://" + f.runner.Listen + "/mcp/"
	token, ok := strings.CutPrefix(mcpServerURL(t, args), base)
	if !ok || len(token) < 43 || strings.Contains(token, "/") {
		t.Errorf("MCP URL token = %q, want a long token under %s", token, base)
	}
	if !slices.Contains(args, "--strict-mcp-config") {
		t.Errorf("args %q lack --strict-mcp-config", args)
	}
}

func TestRunOnce_StoresOnlyTheSHA256OfTheRunsMCPToken(t *testing.T) {
	// Given a claude that records how it was run
	f := newFixture(t, "")
	called := recordClaude(t)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the runs table holds the SHA-256 hex of the token claude got, and not the token
	token := strings.TrimPrefix(mcpServerURL(t, called().args), "http://"+f.runner.Listen+"/mcp/")
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var stored string
	if err := db.QueryRowContext(t.Context(), "SELECT mcp_token_hash FROM runs").Scan(&stored); err != nil {
		t.Fatalf("read mcp_token_hash: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	if want := hex.EncodeToString(sum[:]); stored != want {
		t.Errorf("mcp_token_hash = %q, want the token's SHA-256 %q", stored, want)
	}
}

func TestRunOnce_GivesClaudeTheTimeLimitAsItsMCPToolTimeout(t *testing.T) {
	tests := []struct {
		name  string
		limit time.Duration
		want  string
	}{
		{name: "the default hour", limit: 0, want: "3600000"},
		{name: "the station's time_limit", limit: 90 * time.Second, want: "90000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station with the time limit and a claude that records how it was run
			f := newFixture(t, "")
			f.runner.Definition.Factories[0].Stations[0].TimeLimit = tt.limit
			called := recordClaude(t)

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then claude's MCP_TOOL_TIMEOUT is the time limit in milliseconds
			if got := called().mcpToolTimeout; got != tt.want {
				t.Errorf("MCP_TOOL_TIMEOUT = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunOnce_FailsAStationWithADeferredToolWithoutStartingClaude(t *testing.T) {
	// Given a station that lists open_pr, and a claude that counts its calls
	f := newFixture(t, "")
	station := &f.runner.Definition.Factories[0].Stations[0]
	station.Tools = append(station.Tools, definition.Tool{Name: "open_pr"})
	calls := filepath.Join(t.TempDir(), "calls")
	fakeClaudeScript(t, "echo call >> '"+calls+"'\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run failed naming open_pr, and claude never ran
	d := detail(t, f.store)
	want := "station implement uses open_pr, which this engine does not implement yet"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", d.Run, want)
	}
	if _, err := os.Stat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("claude calls file: %v, want claude never run", err)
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
	waitFor(t, "two claudes running", func() bool {
		entries, err := os.ReadDir(running)
		return err == nil && len(entries) >= 2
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

// reminderPrompt is the prompt of the reminder turn an agent gets when it ends its turn without calling finish.
const reminderPrompt = "You ended your turn without calling `finish`, so your work has not been handed on. " +
	"If the work is done, call `finish` now, as the How to finish section says. " +
	"If you cannot do it, end your turn with one message that starts with \"I stopped:\" and gives the reason."

// countingClaude puts a claude on PATH that records its working dir and arguments for each start, then runs the
// script for that start: first on the first start, then on every later one. It returns a reader of the starts.
func countingClaude(t *testing.T, first, then string) func() []claudeCall {
	t.Helper()
	out := t.TempDir()
	fakeClaudeScript(t, `n=$(( $(ls '`+out+`' | wc -l) + 1 ))
{ pwd -P; for a in "$@"; do printf '%s\0' "$a"; done; } > '`+out+`/'$n
if [ "$n" -eq 1 ]; then
`+first+`
else
`+then+`
fi`)
	return func() []claudeCall {
		t.Helper()
		files, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		calls := make([]claudeCall, len(files))
		for i := range files {
			raw, err := os.ReadFile(filepath.Join(out, strconv.Itoa(i+1)))
			if err != nil {
				t.Fatal(err)
			}
			dir, args, _ := strings.Cut(string(raw), "\n")
			calls[i] = claudeCall{dir: dir, args: strings.Split(strings.TrimSuffix(args, "\x00"), "\x00")}
		}
		return calls
	}
}

func TestRunOnce_GivesAnAgentThatNeverCallsFinishOneReminderTurnThenFailsTheRun(t *testing.T) {
	// Given a claude that prints the successful stream and exits 0 without calling finish, every time it is started
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "success.jsonl") + "'"
	starts := countingClaude(t, stream, stream)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude was started twice, the second time resuming the stream's session in the same worktree with the
	// reminder prompt and the same MCP config and tools, and the run failed for want of finish
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("claude was started %d times, want 2", len(calls))
	}
	first, second := calls[0], calls[1]
	if got, want := flagValue(t, second.args, "--resume"), "5f2c9a3e-1b7d-4c1e-9a0b-2f6d8e4c7a10"; got != want {
		t.Errorf("--resume = %q, want %q", got, want)
	}
	if got := flagValue(t, second.args, "-p"); got != reminderPrompt {
		t.Errorf("reminder prompt = %q, want %q", got, reminderPrompt)
	}
	if second.dir != first.dir {
		t.Errorf("reminder ran in %q, want the first turn's %q", second.dir, first.dir)
	}
	for _, flag := range []string{"--mcp-config", "--allowedTools", "--model"} {
		if a, b := flagValue(t, first.args, flag), flagValue(t, second.args, flag); a != b {
			t.Errorf("reminder %s = %q, want the first turn's %q", flag, b, a)
		}
	}
	d := detail(t, f.store)
	want := "the agent ended its turn without calling finish"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_EndsTheRunDoneWhenTheAgentCallsFinishOnTheReminderTurn(t *testing.T) {
	// Given a claude that skips finish on its first start and calls it on the next
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "success.jsonl") + "'"
	countingClaude(t, stream, "finish_ok\n"+stream)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done {
		t.Fatalf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_FailsWithTheAgentsMessageWithoutAReminderWhenItStartsWithIStopped(t *testing.T) {
	// Given a claude whose last message starts with "I stopped:" and that does not call finish
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "stopped.jsonl") + "'"
	starts := countingClaude(t, stream, stream)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude was started once and the run failed with that message
	if n := len(starts()); n != 1 {
		t.Errorf("claude was started %d times, want 1", n)
	}
	d := detail(t, f.store)
	want := "I stopped: the issue names a file that is not in the repository."
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_GivesNoReminderToAFirstTurnThatHangsPastTheTimeLimit(t *testing.T) {
	// Given a station with a time limit of 200ms and a claude that hangs on its first start
	f := newFixture(t, "")
	f.runner.Definition.Factories[0].Stations[0].TimeLimit = 200 * time.Millisecond
	starts := countingClaude(t, "exec sleep 30", "finish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude was started once and the run failed at the time limit
	if n := len(starts()); n != 1 {
		t.Errorf("claude was started %d times, want 1", n)
	}
	d := detail(t, f.store)
	want := "stopped at the time limit of 200ms"
	if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_StoresTheTokensOfBothTurnsWhenTheAgentGetsAReminder(t *testing.T) {
	// Given a claude that prints the stream with tool calls, of 1545 input and 210 output tokens, and never calls finish
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "tools.jsonl") + "'"
	countingClaude(t, stream, stream)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds the tokens of both turns
	d := detail(t, f.store)
	if d.Run == nil || d.Run.InputTokens != 3090 || d.Run.OutputTokens != 420 {
		t.Errorf("run = %+v, want 3090 input and 420 output tokens", d.Run)
	}
}
