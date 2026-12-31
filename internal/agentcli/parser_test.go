package agentcli_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/factory"
)

var now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

// recordedLines reads a recording of run's testdata, which the engine's tests share.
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

func feed[P agentcli.Parser](p P, lines []string) P {
	for _, line := range lines {
		p.Feed([]byte(line), now)
	}
	return p
}

func feedAll(lines []string) *agentcli.StreamParser {
	return feed(agentcli.NewStreamParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)
}

func feedCodex(lines []string) *agentcli.CodexParser {
	return feed(agentcli.NewCodexParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)
}

func TestStreamParser_ReportsTheResultsFourKindsOfTokensApart(t *testing.T) {
	t.Parallel()

	// Given a result line of 10 input, 20 cache creation, 30 cache read and 40 output tokens
	lines := []string{`{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"s1",` +
		`"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30,"output_tokens":40}}`}

	// When feeding it to a parser
	p := feedAll(lines)

	// Then it reports each kind in its own field
	usage, ok := p.Result()
	if !ok {
		t.Fatal("Result() reports no result")
	}
	want := factory.Usage{InputTokens: 10, CacheCreationTokens: 20, CacheReadTokens: 30, OutputTokens: 40}
	if diff := cmp.Diff(want, usage); diff != "" {
		t.Errorf("usage (-want +got):\n%s", diff)
	}
}

func TestStreamParser_KeepsTheSessionIDOfTheStream(t *testing.T) {
	t.Parallel()

	// Given the recorded successful stream
	lines := recordedLines(t, "success.jsonl")

	// When the parser reads it
	p := feedAll(lines)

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
	p := feedAll(lines)

	// Then the last message is the second message's text
	if got, want := p.LastMessage(), "I stopped: no access."; got != want {
		t.Errorf("LastMessage() = %q, want %q", got, want)
	}
}

func TestCodexParser_TakesTheThreadStartedThreadIDAsItsSession(t *testing.T) {
	t.Parallel()

	// Given a recorded codex stream
	lines := recordedLines(t, "codex/success.jsonl")

	// When feeding it to a codex parser
	p := feedCodex(lines)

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
	p := feedCodex(lines)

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
	p := feedCodex(lines)

	// Then the result came, with the uncached input, the cache read and the output apart
	usage, ok := p.Result()
	want := factory.Usage{InputTokens: 24763 - 24448, OutputTokens: 122, CacheReadTokens: 24448}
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
	p := feedCodex(lines)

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
			p := feedCodex(lines)

			// Then the result error is its message
			if got := p.ResultError(); got != tt.want {
				t.Errorf("ResultError() = %q, want %q", got, tt.want)
			}
		})
	}
}

func toolNames(p agentcli.Parser, lines []string) []string {
	var names []string
	for _, line := range lines {
		for _, out := range p.Feed([]byte(line), now) {
			for _, call := range out.Tools {
				names = append(names, call.Name)
			}
		}
	}
	return names
}

func TestStreamParser_ShowsAnMCPServersToolAsServerSlashTool(t *testing.T) {
	t.Parallel()

	// Given a claude stream calling the factory endpoint's aws__describe_services and then its own finish
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"t1",` +
			`"name":"mcp__schematicx__aws__describe_services","input":{}}]},"session_id":"s1"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
		`{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"tool_use","id":"t2",` +
			`"name":"mcp__schematicx__finish","input":{}}]},"session_id":"s1"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"ok"}]}}`,
	}

	// When feeding it to a parser
	names := toolNames(agentcli.NewStreamParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)

	// Then the server's tool shows as aws/describe_services and the factory's own as finish
	if diff := cmp.Diff([]string{"aws/describe_services", "finish"}, names); diff != "" {
		t.Errorf("tool names (-want +got):\n%s", diff)
	}
}

func TestCodexParser_ShowsAnMCPServersToolAsServerSlashTool(t *testing.T) {
	t.Parallel()

	// Given a codex stream calling the factory endpoint's aws__describe_services and then its own read_pr
	lines := []string{
		`{"type":"item.started","item":{"id":"i1","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"aws__describe_services","arguments":{},"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"i1","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"aws__describe_services","arguments":{},"result":{"content":[]},"status":"completed"}}`,
		`{"type":"item.started","item":{"id":"i2","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"read_pr","arguments":{"number":12},"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"i2","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"read_pr","arguments":{"number":12},"result":{"content":[]},"status":"completed"}}`,
	}

	// When feeding it to a codex parser
	names := toolNames(agentcli.NewCodexParser(slog.New(slog.NewTextHandler(io.Discard, nil))), lines)

	// Then the server's tool shows as aws/describe_services and the factory's own as read_pr
	if diff := cmp.Diff([]string{"aws/describe_services", "read_pr"}, names); diff != "" {
		t.Errorf("tool names (-want +got):\n%s", diff)
	}
}

func toolCalls(outputs []agentcli.Output) []agentcli.ToolCall {
	var calls []agentcli.ToolCall
	for _, out := range outputs {
		calls = append(calls, out.Tools...)
	}
	return calls
}

func feedCalls(p agentcli.Parser, lines []string) []agentcli.ToolCall {
	var calls []agentcli.ToolCall
	for _, line := range lines {
		calls = append(calls, toolCalls(p.Feed([]byte(line), now))...)
	}
	return calls
}

func TestStreamParser_GivesACallWhoseStreamEndedBeforeItsResultAtTheEndWithItsFullInputAsFailed(t *testing.T) {
	t.Parallel()

	// Given a claude stream whose last line is a Bash call with a long command, which never got its result
	command := "go test ./... " + strings.Repeat("-run X ", 60)
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash",` +
			`"input":{"command":"` + command + `"}}]}}`,
	}
	p := feedAll(lines)

	// When the stream ends
	calls := toolCalls(p.Unanswered(now))

	// Then the call comes out failed with no answer and its full input
	want := []agentcli.ToolCall{{
		Name: "Bash", Arg: string([]rune(command)[:199]) + "…", Detail: agentcli.NoAnswer, State: agentcli.ToolFailed,
		Input: `{"command":"` + command + `"}`,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("unanswered calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_GivesACommandWhoseStreamEndedBeforeItCompletedAtTheEndWithItsFullInputAsFailed(t *testing.T) {
	t.Parallel()

	// Given a codex stream whose last line starts a command, which never completed
	command := "bash -lc 'go test ./... " + strings.Repeat("-run X ", 60) + "'"
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"` + command + `",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
	}
	p := feedCodex(lines)

	// When the stream ends
	calls := toolCalls(p.Unanswered(now))

	// Then the command comes out failed with no answer and its full input
	want := []agentcli.ToolCall{{
		Name: "Bash", Arg: string([]rune(command)[:199]) + "…", Detail: agentcli.NoAnswer, State: agentcli.ToolFailed,
		Input: command,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("unanswered calls (-want +got):\n%s", diff)
	}
}

func TestStreamParser_KeepsAToolResultInFullWhileItsDetailIsItsFirstLine(t *testing.T) {
	t.Parallel()

	// Given a Read call whose result is 30 lines of 20 characters
	var result strings.Builder
	for i := range 30 {
		fmt.Fprintf(&result, "line %02d of the file\n", i)
	}
	encoded, err := json.Marshal(result.String())
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Read",` +
			`"input":{"file_path":"a.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":` +
			string(encoded) + `}]}}`,
	}

	// When feeding the lines to a parser
	calls := feedCalls(agentcli.NewStreamParser(slog.New(slog.DiscardHandler)), lines)

	// Then the call keeps the whole result and its input, with the arg and detail as the page shows them
	want := []agentcli.ToolCall{{
		Name: "Read", Arg: "a.go", Detail: "line 00 of the file", State: agentcli.ToolOK,
		Input: `{"file_path":"a.go"}`, Output: result.String(),
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_KeepsACompletedCommandsOutputInFullWithItsExitCode(t *testing.T) {
	t.Parallel()

	// Given a command that completed with 30 lines of 20 characters and exit code 1
	var output strings.Builder
	for i := range 30 {
		fmt.Fprintf(&output, "line %02d of the test\n", i)
	}
	encoded, err := json.Marshal(output.String())
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"bash -lc 'go test'",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"bash -lc 'go test'",` +
			`"aggregated_output":` + string(encoded) + `,"exit_code":1,"status":"failed"}}`,
	}

	// When feeding the lines to a codex parser
	calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

	// Then the call keeps the whole output and the exit code, failed, with the arg and no detail as before
	want := []agentcli.ToolCall{{
		Name: "Bash", Arg: "bash -lc 'go test'", State: agentcli.ToolFailed, Input: "bash -lc 'go test'",
		Output: output.String() + "exit code 1",
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_KeepsAnMCPCallsResultAndAFailedOnesError(t *testing.T) {
	t.Parallel()

	// Given a read_pr call that completed with its result and a read_issue call that failed with an error
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx","tool":"read_pr",` +
			`"arguments":{"number":12},"result":null,"error":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx","tool":"read_pr",` +
			`"arguments":{"number":12},"result":{"content":[{"type":"text","text":"PR #12\nOpen"}]},"error":null,` +
			`"status":"completed"}}`,
		`{"type":"item.started","item":{"id":"item_2","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"read_issue","arguments":{"number":3},"result":null,"error":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"mcp_tool_call","server":"schematicx",` +
			`"tool":"read_issue","arguments":{"number":3},"result":null,"error":{"message":"no issue 3"},` +
			`"status":"failed"}}`,
	}

	// When feeding the lines to a codex parser
	calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

	// Then the first keeps its result and the second is failed with its error
	want := []agentcli.ToolCall{
		{Name: "read_pr", Arg: `{"number":12}`, State: agentcli.ToolOK, Input: `{"number":12}`, Output: "PR #12\nOpen"},
		{Name: "read_issue", Arg: `{"number":3}`, State: agentcli.ToolFailed, Input: `{"number":3}`, Output: "no issue 3"},
	}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestStreamParser_KeepsAToolResultOverTheBoundUpToItWithHowMuchWasCut(t *testing.T) {
	t.Parallel()

	// Given a tool result of the bound plus 1000 bytes, ending in a two-byte character across the bound
	text := strings.Repeat("a", agentcli.MaxToolText-1) + "é" + strings.Repeat("b", 999)
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Read",` +
			`"input":{"file_path":"a.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"` + text + `"}]}}`,
	}

	// When feeding the lines to a parser
	calls := feedCalls(agentcli.NewStreamParser(slog.New(slog.DiscardHandler)), lines)

	// Then the output is kept up to the last whole character within the bound, with the bytes past it counted as cut
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	if got, want := calls[0].Output, text[:agentcli.MaxToolText-1]; got != want {
		t.Errorf("output is %d bytes, want the first %d", len(got), len(want))
	}
	if got, want := calls[0].OutputCut, 1001; got != want {
		t.Errorf("OutputCut = %d, want %d", got, want)
	}
}
