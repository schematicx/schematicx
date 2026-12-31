package httpapi_test

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/httpapi"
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

	// Then a tools step holds the command with its full input, failed without an answer
	var calls []factory.ToolCall
	for _, st := range got.Steps {
		if st.Kind == factory.KindTools {
			calls = append(calls, st.Data.Tools...)
		}
	}
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./internal/...", Detail: "no answer: the program ended first",
		State: factory.ToolFailed, Input: `{"command":"go test ./internal/..."}`,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("tool calls in steps (-want +got):\n%s", diff)
	}
}

func TestRunner_StoresAToolAnswerOverTheBoundUpToItWithoutTheReportBeingRefused(t *testing.T) {
	t.Parallel()

	// Given G-1 whose claude's tool call answers 6 MiB, over the 1 MiB bound, through a runner API whose body limit
	// is 4 MiB
	const answer, bound = 6 << 20, 1 << 20
	f, _ := newServerOverHTTP(t, nil, func(a *httpapi.RunnerAPI) { a.MaxBody = 4 << 20 })
	eng, _ := newStreamEngine(t, f)
	installClaude(t, eng, "finish_ok\necho '"+bashToolUse+"'\n"+
		`printf '%s' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"'`+"\n"+
		"head -c "+strconv.Itoa(answer)+" /dev/zero | tr '\\0' a\n"+
		`echo '"}]}}'`+"\n"+
		"cat '"+successStream(t)+"'")

	// When the run goes to its end
	runOnce(t, eng)

	// Then it is done, and its call keeps the first 1 MiB of the answer and how much was cut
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
	if len(calls) != 1 || calls[0].Output != strings.Repeat("a", bound) || calls[0].OutputCut != answer-bound {
		t.Errorf("calls = %d, want one whose output is %d bytes of a with %d cut", len(calls), bound, answer-bound)
	}
}
