package engine_test

import (
	"io"
	"log/slog"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

func feedCodex(t *testing.T, lines []string) []parsedEntry {
	t.Helper()
	return feedParser(t, runner.NewCodexParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)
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
			want:  []parsedEntry{{Kind: "message", Data: factory.MessageData{Text: "Done."}}},
		},
		{
			name: "a completed MCP tool call is a tool step named after its tool",
			lines: []string{
				mcpToolCallStarted("read_pr", `{"number":12}`),
				`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx",` +
					`"tool":"read_pr","arguments":{"number":12},"result":{"content":[{"type":"text","text":"PR #12"}]},` +
					`"error":null,"status":"completed"}}`,
			},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "read_pr", Arg: `{"number":12}`, State: "ok"},
			}}}},
		},
		{
			name:  "a report call is a report entry with its progress sentence, not a tool step",
			lines: []string{mcpToolCallStarted("report", `{"progress":"Writing the tests."}`)},
			want:  []parsedEntry{{Kind: "report", Data: factory.ReportData{Text: "Writing the tests."}}},
		},
		{
			name: "a completed shell command is a Bash step on the command",
			lines: []string{
				`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"bash -lc ls",` +
					`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
				`{"type":"item.completed","item":{"id":"item_2","type":"command_execution","command":"bash -lc ls",` +
					`"aggregated_output":"README.md\n","exit_code":0,"status":"completed"}}`,
			},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "Bash", Arg: "bash -lc ls", State: "ok"},
			}}}},
		},
		{
			name: "a failed shell command is a failed Bash step",
			lines: []string{
				`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"bash -lc 'go test'",` +
					`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
				`{"type":"item.completed","item":{"id":"item_2","type":"command_execution",` +
					`"command":"bash -lc 'go test'","aggregated_output":"FAIL\n","exit_code":1,"status":"failed"}}`,
			},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "Bash", Arg: "bash -lc 'go test'", State: "failed"},
			}}}},
		},
		{
			name:  "a started tool call is a running tool step before it completes",
			lines: []string{mcpToolCallStarted("read_pr", `{"number":12}`)},
			want: []parsedEntry{{Kind: "tools", Data: factory.ToolsData{Tools: []factory.ToolCall{
				{Name: "read_pr", Arg: `{"number":12}`, State: "running"},
			}}}},
		},
		{
			name: "other lines give nothing",
			lines: []string{
				`{"type":"turn.started"}`,
				`{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"thinking"}}`,
				`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","tool":"report",` +
					`"arguments":{"progress":"Done."},"status":"completed"}}`,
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
			got := feedCodex(t, tt.lines)

			// Then the entries come out in order
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("entries (-want +got):\n%s", diff)
			}
		})
	}
}
