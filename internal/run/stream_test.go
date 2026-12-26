package run_test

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

	"github.com/schematicx/schematicx/internal/run"
)

type parsedEntry struct {
	Kind string
	Data any
}

func recordedLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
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

func feedAll(t *testing.T, lines []string) (*run.StreamParser, []parsedEntry) {
	t.Helper()
	p := run.NewStreamParser(slog.New(slog.NewTextHandler(io.Discard, nil)))
	var got []parsedEntry
	for _, line := range lines {
		entries, err := p.Feed([]byte(line), now)
		if err != nil {
			t.Fatalf("Feed(%q): %v", line, err)
		}
		for _, e := range entries {
			var data any
			if err := json.Unmarshal(e.Data, &data); err != nil {
				t.Fatalf("entry %s data %s: %v", e.Kind, e.Data, err)
			}
			got = append(got, parsedEntry{Kind: e.Kind, Data: data})
		}
	}
	return p, got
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
				{Kind: "message", Data: run.MessageData{Text: "I will look at the button first."}},
				{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
					{Name: "Read", Arg: "web/src/Button.tsx", Detail: "export function Button() {", State: "ok"},
				}}},
				{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
					{Name: "Grep", Arg: "web/src", Detail: "No matches found", State: "ok"},
					{Name: "Bash", Arg: "npm test", Detail: "npm ERR! missing script: test", State: "failed"},
				}}},
				{Kind: "message", Data: run.MessageData{Text: "The button needs an aria-label."}},
				{Kind: "done", Data: run.EndData{At: "2026-12-16T09:00:00Z", Text: "The button gets the label Save."}},
			},
		},
		{
			name:  "malformed and unknown lines are skipped",
			lines: recordedLines(t, "malformed.jsonl"),
			want: []parsedEntry{
				{Kind: "message", Data: run.MessageData{Text: "Looking around."}},
				{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
					{Name: "Glob", Arg: "**/*.go", Detail: "main.go", State: "ok"},
				}}},
				{Kind: "done", Data: run.EndData{At: "2026-12-16T09:00:00Z", Text: "Nothing to change."}},
			},
		},
		{
			name:  "an input without a known field is shown as compact JSON",
			lines: []string{toolUse("t1", "TodoWrite", `{ "todos" : [ "a" ] }`), toolResult("t1", `"saved"`)},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "TodoWrite", Arg: `{"todos":["a"]}`, Detail: "saved", State: "ok"},
			}}}},
		},
		{
			name:  "a long arg and detail are cut to 200 characters",
			lines: []string{toolUse("t1", "WebFetch", `{"url":"`+long+`"}`), toolResult("t1", `"`+long+`"`)},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "WebFetch", Arg: long[:199] + "…", Detail: long[:199] + "…", State: "ok"},
			}}}},
		},
		{
			name: "the factory's report tool is shown by its own name with the progress sentence",
			lines: []string{
				toolUse("t1", "mcp__schematicx__report", `{"progress":"Writing the tests."}`), toolResult("t1", `"ok"`),
			},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "report", Arg: "Writing the tests.", Detail: "ok", State: "ok"},
			}}}},
		},
		{
			name: "a later group whose results all came is emitted while an earlier one still waits",
			lines: []string{
				toolUse("a", "Read", `{"file_path":"a.go"}`),
				toolUse("b", "Read", `{"file_path":"b.go"}`),
				toolResult("b", `"package b"`),
			},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "Read", Arg: "b.go", Detail: "package b", State: "ok"},
			}}}},
		},
		{
			name:  "a tool call without its result yet gives no entry",
			lines: []string{toolUse("t1", "Read", `{"file_path":"a.go"}`)},
			want:  nil,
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
			_, got := feedAll(t, tt.lines)

			// Then the entries they complete come out in order
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("entries (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStreamParser_ReportsTheResultsFourKindsOfTokensApart(t *testing.T) {
	t.Parallel()

	// Given a result line of 10 input, 20 cache creation, 30 cache read and 40 output tokens
	lines := []string{`{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"s1",` +
		`"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30,"output_tokens":40}}`}

	// When feeding it to a parser
	p, _ := feedAll(t, lines)

	// Then it reports each kind in its own field
	usage, ok := p.Result()
	if !ok {
		t.Fatal("Result() reports no result")
	}
	want := run.Usage{InputTokens: 10, CacheCreationTokens: 20, CacheReadTokens: 30, OutputTokens: 40}
	if diff := cmp.Diff(want, usage); diff != "" {
		t.Errorf("usage (-want +got):\n%s", diff)
	}
}

func TestStreamParser_KeepsTheSessionIDOfTheStream(t *testing.T) {
	t.Parallel()

	// Given the recorded successful stream
	lines := recordedLines(t, "success.jsonl")

	// When the parser reads it
	p, _ := feedAll(t, lines)

	// Then it reports the stream's session id
	if got, want := p.SessionID(), "5f2c9a3e-1b7d-4c1e-9a0b-2f6d8e4c7a10"; got != want {
		t.Errorf("SessionID() = %q, want %q", got, want)
	}
}

func TestStreamParser_KeepsTheTextOfTheLastAssistantMessage(t *testing.T) {
	t.Parallel()

	// Given a stream with two assistant messages, the second with a text block and then a tool call
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"First."}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"I stopped: no access."}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]}}`,
	}

	// When the parser reads it
	p, _ := feedAll(t, lines)

	// Then the last message is the second message's text
	if got, want := p.LastMessage(), "I stopped: no access."; got != want {
		t.Errorf("LastMessage() = %q, want %q", got, want)
	}
}
