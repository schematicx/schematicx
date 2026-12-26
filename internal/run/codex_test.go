package run_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/run"
)

func feedCodex(t *testing.T, lines []string) (*run.CodexParser, []parsedEntry) {
	t.Helper()
	p := run.NewCodexParser(slog.New(slog.NewTextHandler(io.Discard, nil)))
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

func mcpToolCallStarted(tool, arguments string) string {
	return `{"type":"item.started","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx","tool":"` + tool +
		`","arguments":` + arguments + `,"status":"in_progress"}}`
}

func TestCodexParser_GivesTheEntriesOfEachLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		lines []string
		want  []parsedEntry
	}{
		{
			name:  "an agent message is a message",
			lines: []string{`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Done."}}`},
			want:  []parsedEntry{{Kind: "message", Data: run.MessageData{Text: "Done."}}},
		},
		{
			name:  "an MCP tool call is a tool step named after its tool",
			lines: []string{mcpToolCallStarted("read_pr", `{"number":12}`)},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "read_pr", Arg: `{"number":12}`, State: "ok"},
			}}}},
		},
		{
			name:  "a report call is a report entry with its progress sentence, not a tool step",
			lines: []string{mcpToolCallStarted("report", `{"progress":"Writing the tests."}`)},
			want:  []parsedEntry{{Kind: "report", Data: run.ReportData{Text: "Writing the tests."}}},
		},
		{
			name: "a shell command is a Bash step on the command",
			lines: []string{
				`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"bash -lc ls",` +
					`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
			},
			want: []parsedEntry{{Kind: "tools", Data: run.ToolsData{Tools: []run.ToolCall{
				{Name: "Bash", Arg: "bash -lc ls", State: "ok"},
			}}}},
		},
		{
			name: "other lines give nothing",
			lines: []string{
				`{"type":"turn.started"}`,
				`{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"thinking"}}`,
				`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"ls"}}`,
				`not json`,
			},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the lines of a case
			want := make([]parsedEntry, 0, len(tt.want))
			for _, e := range tt.want {
				want = append(want, parsedEntry{Kind: e.Kind, Data: asJSONValue(t, e.Data)})
			}

			// When feeding them to a codex parser
			_, got := feedCodex(t, tt.lines)

			// Then the entries come out in order
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("entries (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCodexParser_TakesTheThreadStartedThreadIDAsItsSession(t *testing.T) {
	t.Parallel()

	// Given a recorded codex stream
	lines := recordedLines(t, "codex/success.jsonl")

	// When feeding it to a codex parser
	p, _ := feedCodex(t, lines)

	// Then its session is the thread id
	if got := p.SessionID(); got != "0199a213-81c0-7800-8aa1-bbab2a035a53" {
		t.Errorf("SessionID() = %q, want the thread id", got)
	}
}

func TestCodexParser_KeepsTheLastAgentMessage(t *testing.T) {
	t.Parallel()

	// Given two agent messages
	lines := []string{
		`{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"First."}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"I stopped: no access."}}`,
	}

	// When feeding them to a codex parser
	p, _ := feedCodex(t, lines)

	// Then the last message is the second
	if got := p.LastMessage(); got != "I stopped: no access." {
		t.Errorf("LastMessage() = %q, want the second message", got)
	}
}

func TestCodexParser_ReportsACompletedTurnsUsageWithCachedInputKeptApart(t *testing.T) {
	t.Parallel()

	// Given a recorded stream whose turn completed with 24763 input tokens, 24448 of them cached, and 122 output
	lines := recordedLines(t, "codex/success.jsonl")

	// When feeding it to a codex parser
	p, _ := feedCodex(t, lines)

	// Then the result came, with the uncached input, the cache read and the output apart
	usage, ok := p.Result()
	want := run.Usage{InputTokens: 24763 - 24448, OutputTokens: 122, CacheReadTokens: 24448}
	if !ok || usage != want {
		t.Errorf("Result() = %+v, %v, want %+v, true", usage, ok, want)
	}
	if p.ResultError() != "" {
		t.Errorf("ResultError() = %q, want none", p.ResultError())
	}
}

func TestCodexParser_ReportsNoResultWithoutACompletedTurn(t *testing.T) {
	t.Parallel()

	// Given a stream that stops before its turn completed
	lines := recordedLines(t, "codex/no_turn_completed.jsonl")

	// When feeding it to a codex parser
	p, _ := feedCodex(t, lines)

	// Then no result came
	if usage, ok := p.Result(); ok {
		t.Errorf("Result() = %+v, true, want no result", usage)
	}
}

func TestCodexParser_GivesTheErrorOfAFailedTurnOrErrorLine(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 400)
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "a failed turn", line: `{"type":"turn.failed","error":{"message":"usage limit reached"}}`,
			want: "usage limit reached",
		},
		{
			name: "a failed turn's long message cut to 300 characters",
			line: `{"type":"turn.failed","error":{"message":"` + long + `"}}`, want: long[:300],
		},
		{
			name: "a failed turn without a message", line: `{"type":"turn.failed","error":{}}`,
			want: "codex reported an error",
		},
		{name: "an error line", line: `{"type":"error","message":"stream disconnected"}`, want: "stream disconnected"},
		{name: "an error line without a message", line: `{"type":"error"}`, want: "codex reported an error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given the line
			lines := []string{tt.line}

			// When feeding it to a codex parser
			p, _ := feedCodex(t, lines)

			// Then the result error is its message
			if got := p.ResultError(); got != tt.want {
				t.Errorf("ResultError() = %q, want %q", got, tt.want)
			}
		})
	}
}
