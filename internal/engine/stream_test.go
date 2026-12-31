package engine_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

type parsedEntry struct {
	Kind string
	Data any
}

func recordedLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "engine", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

func asJSONValue(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// feedParser feeds lines to p one at a time and converts what it gives into run entries as the store keeps them, each
// answer set on its call, and each tool call with only the fields the page shows, a waiting one as running.
func feedParser(t *testing.T, p runner.Parser, lines []string) []parsedEntry {
	t.Helper()
	var entries []factory.Entry
	for _, line := range lines {
		for _, o := range p.Feed([]byte(line), now) {
			e, err := engine.OutputEntry(o)
			if err != nil {
				t.Fatalf("OutputEntry(%+v): %v", o, err)
			}
			if e.Kind == factory.KindAnswer {
				setAnswer(t, entries, e)
				continue
			}
			entries = append(entries, e)
		}
	}
	got := make([]parsedEntry, 0, len(entries))
	for _, e := range entries {
		if e.Kind == factory.KindTools {
			var d factory.ToolsData
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			for i, c := range d.Tools {
				d.Tools[i] = factory.ToolCall{Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State}
				if c.Waiting {
					d.Tools[i].State = factory.ToolRunning
				}
			}
			e.Data = mustJSON(t, d)
		}
		var data any
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
		}
		got = append(got, parsedEntry{Kind: e.Kind, Data: data})
	}
	return got
}

// setAnswer sets the answer entry a on its call in the latest of entries holding it.
func setAnswer(t *testing.T, entries []factory.Entry, a factory.Entry) {
	t.Helper()
	var data factory.AnswerData
	if err := json.Unmarshal(a.Data, &data); err != nil {
		t.Fatal(err)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		var d factory.ToolsData
		if entries[i].Kind != factory.KindTools || json.Unmarshal(entries[i].Data, &d) != nil {
			continue
		}
		for j := range d.Tools {
			if d.Tools[j].ID == data.ID {
				d.Tools[j].Answer(data)
				entries[i].Data = mustJSON(t, d)
				return
			}
		}
	}
	t.Fatalf("answer %s has no call", a.Data)
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func feedAll(t *testing.T, lines []string) []parsedEntry {
	t.Helper()
	return feedParser(t, runner.NewClaudeParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)
}

func toolUse(id, name, input string) string {
	return `{"type":"assistant","message":{"id":"msg_` + id + `","content":[{"type":"tool_use","id":"` + id +
		`","name":"` + name + `","input":` + input + `}]}}`
}

func toolResult(id, content string) string {
	return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","content":` +
		content + `}]}}`
}

func TestStreamParser_TurnsRecordedLinesIntoEntriesInOrder(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 300)
	tests := []struct {
		name  string
		lines []string
		want  []parsedEntry
	}{
		{
			name:  "tool calls, a failing tool and two tool calls in one message",
			lines: recordedLines(t, "tools.jsonl"),
			want: []parsedEntry{
				{Kind: "message", Data: factory.MessageData{Text: "I will look at the button first."}},
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Read", Arg: "web/src/Button.tsx", Detail: "export function Button() {", State: "ok"},
				}}},
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Grep", Arg: "web/src", Detail: "No matches found", State: "ok"},
				}}},
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Bash", Arg: "npm test", Detail: "npm ERR! missing script: test", State: "failed"},
				}}},
				{Kind: "message", Data: factory.MessageData{Text: "The button needs an aria-label."}},
				{Kind: "done", Data: factory.EndData{At: "2026-12-16T09:00:00Z", Text: "The button gets the label Save."}},
			},
		},
		{
			name:  "malformed and unknown lines are skipped",
			lines: recordedLines(t, "malformed.jsonl"),
			want: []parsedEntry{
				{Kind: "message", Data: factory.MessageData{Text: "Looking around."}},
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Glob", Arg: "**/*.go", Detail: "main.go", State: "ok"},
				}}},
				{Kind: "done", Data: factory.EndData{At: "2026-12-16T09:00:00Z", Text: "Nothing to change."}},
			},
		},
		{
			name:  "an input without a known field is shown as compact JSON",
			lines: []string{toolUse("t1", "TodoWrite", `{ "todos" : [ "a" ] }`), toolResult("t1", `"saved"`)},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "TodoWrite", Arg: `{"todos":["a"]}`, Detail: "saved", State: "ok"},
			}}}},
		},
		{
			name:  "a long arg and detail are cut to 200 characters",
			lines: []string{toolUse("t1", "WebFetch", `{"url":"`+long+`"}`), toolResult("t1", `"`+long+`"`)},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "WebFetch", Arg: long[:199] + "…", Detail: long[:199] + "…", State: "ok"},
			}}}},
		},
		{
			name: "the factory's report tool is shown by its own name with the progress sentence",
			lines: []string{
				toolUse("t1", "mcp__schematicx__report", `{"progress":"Writing the tests."}`), toolResult("t1", `"ok"`),
			},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "report", Arg: "Writing the tests.", Detail: "ok", State: "ok"},
			}}}},
		},
		{
			name: "a later call whose result came is answered while an earlier one still runs",
			lines: []string{
				toolUse("a", "Read", `{"file_path":"a.go"}`),
				toolUse("b", "Read", `{"file_path":"b.go"}`),
				toolResult("b", `"package b"`),
			},
			want: []parsedEntry{
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Read", Arg: "a.go", State: "running"},
				}}},
				{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
					{Name: "Read", Arg: "b.go", Detail: "package b", State: "ok"},
				}}},
			},
		},
		{
			name:  "a tool call without its result yet is a running tool step",
			lines: []string{toolUse("t1", "Read", `{"file_path":"a.go"}`)},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "Read", Arg: "a.go", State: "running"},
			}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the recorded lines of a case
			want := make([]parsedEntry, 0, len(tt.want))
			for _, e := range tt.want {
				want = append(want, parsedEntry{Kind: e.Kind, Data: asJSONValue(t, e.Data)})
			}

			// When feeding them to a parser one at a time
			got := feedAll(t, tt.lines)

			// Then the entries they complete come out in order
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("entries (-want +got):\n%s", diff)
			}
		})
	}
}
