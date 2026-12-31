package httpapi_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
)

const (
	bashToolUse = `{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash",` +
		`"input":{"command":"go test ./internal/..."}}]}}`
	bashToolResult = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1",` +
		`"content":"ok  internal/a\nok  internal/b\n"}]}}`
)

func successStream(t *testing.T) string {
	t.Helper()
	stream, err := filepath.Abs(filepath.Join("..", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return stream
}

// toolsOf is the tools field of each tools entry among entries.
func toolsOf(entries []map[string]any) []any {
	var tools []any
	for _, e := range entries {
		if e["kind"] == factory.KindTools {
			tools = append(tools, e["tools"])
		}
	}
	return tools
}

func TestRunAnswerAndEventStream_ShowToolCallsWithoutTheirFullInputAndAnswer(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude ran go test ./internal/..., answered over two lines, and then finished
	f := newServer(t)
	eng, _ := newStreamEngine(t, f)
	installClaude(t, eng, "finish_ok\necho '"+bashToolUse+"'\nprintf '%s\\n' '"+bashToolResult+"'\ncat '"+successStream(t)+"'")
	runOnce(t, eng)

	// When reading G-1's run answer and its event stream
	answered := toolsOf(detailOf(t, f).Run.Entries)
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	var streamed []map[string]any
	for _, e := range stream.rest() {
		if e.Entry != nil {
			streamed = append(streamed, e.Entry)
		}
	}

	// Then both show the call with its name, arg, detail and state only, as before
	want := []any{[]any{map[string]any{
		"name": "Bash", "arg": "go test ./internal/...", "detail": "ok  internal/a", "state": "ok",
	}}}
	if diff := cmp.Diff(want, answered); diff != "" {
		t.Errorf("run answer's tools (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(want, toolsOf(streamed)); diff != "" {
		t.Errorf("event stream's tools (-want +got):\n%s", diff)
	}
}

func TestReadRunTool_NamesTheLastCommandOfAClaudeThatExitedWith143BeforeItsAnswer(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude starts go test ./internal/... and exits with code 143 before its answer, and a
	// connection granted read_run
	c, eng := newOversightRunServer(t)
	installClaude(t, eng, "sed -n 1p '"+successStream(t)+"'\necho '"+bashToolUse+"'\nexit 143")
	runOnce(t, eng)
	bearer := c.connectWith([]string{"read_run"})

	// When it reads the run's steps
	var got struct {
		Steps []struct {
			Kind string            `json:"kind"`
			Data factory.ToolsData `json:"data"`
		} `json:"steps"`
	}
	answerOf(t, "read_run", c.callWith(bearer, "read_run", `{"ref":"G-1","station":"implement","number":1,"steps":{}}`),
		&got)

	// Then a tools step holds the command with its full input, with no answer recorded
	var calls []factory.ToolCall
	for _, st := range got.Steps {
		if st.Kind == factory.KindTools {
			calls = append(calls, st.Data.Tools...)
		}
	}
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./internal/...", Detail: "no answer recorded",
		State: "unanswered", ID: "t1", Input: `{"command":"go test ./internal/..."}`,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("tool calls in steps (-want +got):\n%s", diff)
	}
}

// bigAnswerClaude is a claude script whose Bash call answers size bytes of a followed by a last line, then finishes.
func bigAnswerClaude(t *testing.T, size int, last string) string {
	t.Helper()
	return "finish_ok\necho '" + bashToolUse + "'\n" +
		`printf '%s' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"'` + "\n" +
		"head -c " + strconv.Itoa(size) + " /dev/zero | tr '\\0' a\n" +
		`printf '%s\n' '\n` + last + `"}]}}'` + "\n" +
		"cat '" + successStream(t) + "'"
}

func TestRunner_StoresTheFirstAndLast32KiBOfALongToolAnswerWithTheCharactersLeftOut(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude's tool call answers 6 MiB and a last line
	const size = 6 << 20
	const last = "\nFAIL internal/z"
	f := newServer(t)
	eng, _ := newStreamEngine(t, f)
	installClaude(t, eng, bigAnswerClaude(t, size, "FAIL internal/z"))

	// When the run goes to its end
	runOnce(t, eng)

	// Then it is done, and its call keeps the answer's first and last 32 KiB with the characters left out between them
	run := latestRun(t, f)
	if run.Status != factory.RunDone {
		t.Fatalf("run = %s (%s), want done", run.Status, run.FailureReason)
	}
	entries, err := f.store.RunEntries(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var calls []factory.ToolCall
	for _, e := range entries {
		if e.Kind != factory.KindTools {
			continue
		}
		var data factory.ToolsData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, data.Tools...)
	}
	left := size + len(last) - 64<<10
	want := strings.Repeat("a", 32<<10) + agentcli.LeftOut(left) + strings.Repeat("a", 32<<10-len(last)) + last
	if len(calls) != 1 || calls[0].Output != want || calls[0].OutputCut != left {
		t.Errorf("calls = %d, want one whose output is the first and last 32 KiB of the answer", len(calls))
	}
}

func TestReadRunTool_ReadsTheTestFailureAtTheEndOfA1MiBAnswer(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude's command answered 1 MiB ending in a test failure, and a connection granted read_run
	const size = 1 << 20
	c, eng := newOversightRunServer(t)
	installClaude(t, eng, bigAnswerClaude(t, size, "FAIL internal/z"))
	runOnce(t, eng)
	bearer := c.connectWith([]string{"read_run"})
	var page struct {
		Steps []struct {
			ID   int64  `json:"id"`
			Kind string `json:"kind"`
		} `json:"steps"`
	}
	answerOf(t, "read_run", c.callWith(bearer, "read_run", `{"ref":"G-1","station":"implement","number":1,"steps":{}}`),
		&page)
	var step int64
	for _, s := range page.Steps {
		if s.Kind == factory.KindTools {
			step = s.ID
		}
	}

	// When it reads the command's step part by part, from each part's next
	var text strings.Builder
	for from := 0; ; {
		var part struct {
			Text string `json:"text"`
			Next int    `json:"next"`
		}
		args := fmt.Sprintf(`{"ref":"G-1","station":"implement","number":1,"step":%d,"from":%d}`, step, from)
		answerOf(t, "read_run", c.callWith(bearer, "read_run", args), &part)
		text.WriteString(part.Text)
		if part.Next == 0 {
			break
		}
		from = part.Next
	}

	// Then the parts make the step's data, whose call's answer ends in the test failure
	var data factory.ToolsData
	if err := json.Unmarshal([]byte(text.String()), &data); err != nil {
		t.Fatalf("step %d's parts are not its data: %v", step, err)
	}
	if len(data.Tools) != 1 || !strings.HasSuffix(data.Tools[0].Output, "aaa\nFAIL internal/z") {
		t.Errorf("step %d's calls = %d, want one whose answer ends in its last line", step, len(data.Tools))
	}
}

func TestGetWorkItem_ShowsAStartedCommandAsRunningUntilItFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		parser func(*slog.Logger) runner.Parser
		start  string
		fail   string
		// detail is the failed call's detail: codex calls show none.
		detail string
	}{
		{
			name:   "claude",
			parser: runner.NewClaudeParser,
			start:  bashToolUse,
			fail: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,` +
				`"content":"FAIL internal/a"}]}}`,
			detail: "FAIL internal/a",
		},
		{
			name:   "codex",
			parser: runner.NewCodexParser,
			start: `{"type":"item.started","item":{"id":"item_1","type":"command_execution",` +
				`"command":"go test ./internal/...","aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
			fail: `{"type":"item.completed","item":{"id":"item_1","type":"command_execution",` +
				`"command":"go test ./internal/...","aggregated_output":"FAIL internal/a\n","exit_code":1,` +
				`"status":"failed"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a session and G-1 whose agent has started go test ./internal/..., which fails later
			f := newServer(t)
			admitted := start.Add(-5 * time.Minute)
			insertWorkItem(t, f.store, factory.WorkItem{
				Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
				Ticket: github.Ticket("acme/widgets", github.Issue{
					Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
				}, factory.InProgress),
				Title: "Label the button", Body: "No label.", Station: "implement", CreatedAt: admitted,
			})
			runID, _, err := f.store.StartRun(t.Context(), "G", 1, admitted, entry(t, factory.KindIssue,
				factory.IssueData{Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:55:00Z"},
				admitted))
			if err != nil {
				t.Fatalf("start run: %v", err)
			}
			parser := tt.parser(slog.New(slog.DiscardHandler))
			feed := func(line string) {
				for _, o := range parser.Feed([]byte(line), admitted) {
					e, err := engine.OutputEntry(o)
					if err != nil {
						t.Fatalf("convert %+v: %v", o, err)
					}
					if _, err := f.store.AddRunEntry(t.Context(), runID, e); err != nil {
						t.Fatalf("add entry: %v", err)
					}
				}
			}
			feed(tt.start)

			// When getting G-1 while the command runs, and again once it failed
			running := toolsOf(detailOf(t, f).Run.Entries)
			feed(tt.fail)
			failed := toolsOf(detailOf(t, f).Run.Entries)

			// Then the command shows as running, and then as failed
			call := func(state, detail string) []any {
				return []any{[]any{map[string]any{
					"name": "Bash", "arg": "go test ./internal/...", "detail": detail, "state": state,
				}}}
			}
			if diff := cmp.Diff(call("running", ""), running); diff != "" {
				t.Errorf("tools while running (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(call("failed", tt.detail), failed); diff != "" {
				t.Errorf("tools once failed (-want +got):\n%s", diff)
			}
		})
	}
}

func TestEventStream_SendsAStartedCommandAgainOnceItFails(t *testing.T) {
	t.Parallel()

	// Given G-1's event stream, opened before its claude runs go test ./internal/..., which fails, and then finishes
	f := newServer(t)
	eng, _ := newStreamEngine(t, f)
	failed := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,` +
		`"content":"FAIL internal/a"}]}}`
	installClaude(t, eng, "finish_ok\necho '"+bashToolUse+"'\nprintf '%s\\n' '"+failed+"'\ncat '"+successStream(t)+"'")
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")

	// When the run goes
	runOnce(t, eng)
	type sent struct {
		Seq      int64
		EntrySeq any
		State    any
	}
	var got []sent
	var last int64
	for _, e := range stream.rest() {
		if e.Seq <= last {
			t.Errorf("event seq %d after %d, want each above the one before", e.Seq, last)
		}
		last = e.Seq
		if e.Entry == nil || e.Entry["kind"] != factory.KindTools {
			continue
		}
		calls, _ := e.Entry["tools"].([]any)
		call, _ := calls[0].(map[string]any)
		got = append(got, sent{Seq: e.Seq, EntrySeq: e.Entry["seq"], State: call["state"]})
	}

	// Then the command's entry comes as running, and later, with its own seq kept, as failed
	if len(got) != 2 {
		t.Fatalf("tools events = %+v, want the call started and then answered", got)
	}
	want := []sent{
		{Seq: got[0].Seq, EntrySeq: float64(got[0].Seq), State: "running"},
		{Seq: got[1].Seq, EntrySeq: float64(got[0].Seq), State: "failed"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("tools events (-want +got):\n%s", diff)
	}
}

// startedCommand is a tools entry of a command, called id, that has no answer yet.
func startedCommand(t *testing.T, id string) factory.Entry {
	t.Helper()
	return entry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: factory.ToolOK, ID: id, Waiting: true,
	}}}, start)
}

func TestPage_ShowsACallWithoutAnAnswerAsRunningOnlyWhileItsRunIs(t *testing.T) {
	t.Parallel()

	end := func(status factory.Status) func(*testing.T, fixture, int64) {
		return func(t *testing.T, f fixture, runID int64) {
			t.Helper()
			if _, err := f.store.EndRun(t.Context(), runID, status, "", start); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tt := range []struct {
		status        string
		move          func(*testing.T, fixture, int64)
		state, detail string
	}{
		{"running", func(*testing.T, fixture, int64) {}, "running", ""},
		{
			"waiting", func(t *testing.T, f fixture, runID int64) { t.Helper(); parkRun(t, f, runID) },
			"unanswered", "no answer recorded",
		},
		{"done", end(factory.RunDone), "unanswered", "no answer recorded"},
		{"failed", end(factory.RunFailed), "unanswered", "no answer recorded"},
	} {
		t.Run(tt.status, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose run started a command that got no answer, and then has the status
			f := newServer(t)
			runID := insertRunningRun(t, f)
			if _, err := f.store.AddRunEntry(t.Context(), runID, startedCommand(t, "t1")); err != nil {
				t.Fatal(err)
			}
			tt.move(t, f, runID)

			// When reading G-1, its agent's run and its event stream
			item := toolsOf(detailOf(t, f).Run.Entries)
			code, body := getAuthed(t, f, "/api/work-items/G-1/agents/"+latestRun(t, f).Station+"/1")
			var agent struct {
				Entries []map[string]any `json:"entries"`
			}
			if err := json.Unmarshal([]byte(body), &agent); err != nil {
				t.Fatalf("agent = %d %s: %v", code, body, err)
			}
			_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
			var streamed []any
			for len(streamed) == 0 {
				e, ok := stream.next()
				if !ok {
					t.Fatal("the stream ended without the command")
				}
				streamed = toolsOf([]map[string]any{e.Entry})
			}

			// Then each shows the command as the run's status says
			want := []any{[]any{map[string]any{
				"name": "Bash", "arg": "go test ./...", "detail": tt.detail, "state": tt.state,
			}}}
			for name, got := range map[string][]any{
				"work item": item, "agent": toolsOf(agent.Entries), "event stream": streamed,
			} {
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("tools of the %s (-want +got):\n%s", name, diff)
				}
			}
		})
	}
}

func TestEventStream_SendsACommandStoredAfterItsRunWaitsAsUnanswered(t *testing.T) {
	t.Parallel()

	// Given G-1's event stream, opened while its run ran, which then sent that the run waits
	f := newServer(t)
	runID := insertRunningRun(t, f)
	_, _, stream := openEvents(t, f, "/api/work-items/G-1/events")
	_, waitSeq := parkRun(t, f, runID)
	f.events.Publish(engine.Event{WorkItem: "G-1", Seq: waitSeq, Status: factory.RunWaiting})

	// When a command without an answer is stored
	publishEntry(t, f, runID, startedCommand(t, "t1"))
	var sent []any
	for len(sent) == 0 {
		e, ok := stream.next()
		if !ok {
			t.Fatal("the stream ended without the command")
		}
		sent = toolsOf([]map[string]any{e.Entry})
	}

	// Then the stream sends it as unanswered
	want := []any{[]any{map[string]any{
		"name": "Bash", "arg": "go test ./...", "detail": "no answer recorded", "state": "unanswered",
	}}}
	if diff := cmp.Diff(want, sent); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestPage_ShowsCallsWithInputsAndAnswersAsBeforeWhileTheRunRunsAndOnceItEnded(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name          string
		end           bool
		state, detail string
	}{
		{"running", false, "running", ""},
		{"ended", true, "unanswered", "no answer recorded"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose run has an answered command and a waiting one, both with their full input stored
			f := newServer(t)
			runID := insertRunningRun(t, f)
			calls := entry(t, factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{
				{
					Name: "Bash", Arg: "go test ./...", Detail: "ok  internal/a", State: factory.ToolOK, ID: "t1",
					Input: `{"command":"go test ./..."}`, InputCut: 2, Output: "ok  internal/a\nok  internal/b", OutputCut: 9,
				},
				{Name: "Read", Arg: "main.go", State: factory.ToolOK, ID: "t2", Input: `{"file_path":"main.go"}`, Waiting: true},
			}}, start)
			if _, err := f.store.AddRunEntry(t.Context(), runID, calls); err != nil {
				t.Fatal(err)
			}
			if tt.end {
				if _, err := f.store.EndRun(t.Context(), runID, factory.RunDone, "", start); err != nil {
					t.Fatal(err)
				}
			}

			// When reading G-1 and its agent's run
			item := toolsOf(detailOf(t, f).Run.Entries)
			code, body := getAuthed(t, f, "/api/work-items/G-1/agents/"+latestRun(t, f).Station+"/1")
			var agent struct {
				Entries []map[string]any `json:"entries"`
			}
			if err := json.Unmarshal([]byte(body), &agent); err != nil {
				t.Fatalf("agent = %d %s: %v", code, body, err)
			}

			// Then both show the answered command as it ended and the waiting one as the run's status says
			want := []any{[]any{
				map[string]any{"name": "Bash", "arg": "go test ./...", "detail": "ok  internal/a", "state": "ok"},
				map[string]any{"name": "Read", "arg": "main.go", "detail": tt.detail, "state": tt.state},
			}}
			for name, got := range map[string][]any{"work item": item, "agent": toolsOf(agent.Entries)} {
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("tools of the %s (-want +got):\n%s", name, diff)
				}
			}
		})
	}
}
