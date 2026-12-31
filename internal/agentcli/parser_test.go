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
	"unicode/utf8"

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
			if out.Kind != agentcli.Tools {
				continue
			}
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

// toolCalls is the calls of outputs as a run keeps them, each with the answers the Answer outputs after it give it.
func toolCalls(outputs []agentcli.Output) []factory.ToolCall {
	var calls []factory.ToolCall
	for _, out := range outputs {
		for _, c := range out.Tools {
			if out.Kind == agentcli.Answer {
				for i := range calls {
					if calls[i].ID == c.ID {
						calls[i].Answer(factory.AnswerData{
							ID: c.ID, State: c.State, Detail: c.Detail, Output: c.Output, OutputCut: c.OutputCut,
						})
					}
				}
				continue
			}
			calls = append(calls, factory.ToolCall{
				Name: c.Name, Arg: c.Arg, Detail: c.Detail, State: c.State, ID: c.ID, Input: c.Input,
				InputCut: c.InputCut, Output: c.Output, OutputCut: c.OutputCut, Waiting: c.Waiting,
			})
		}
	}
	return calls
}

func feedOutputs(p agentcli.Parser, lines []string) []agentcli.Output {
	var outputs []agentcli.Output
	for _, line := range lines {
		outputs = append(outputs, p.Feed([]byte(line), now)...)
	}
	return outputs
}

func feedCalls(p agentcli.Parser, lines []string) []factory.ToolCall {
	return toolCalls(feedOutputs(p, lines))
}

func TestStreamParser_GivesACallWhoseStreamEndedBeforeItsResultAtTheEndWithItsFullInputAsFailed(t *testing.T) {
	t.Parallel()

	// Given a claude stream whose last line is a Bash call with a long command, which never got its result
	command := "go test ./... " + strings.Repeat("-run X ", 60)
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash",` +
			`"input":{"command":"` + command + `"}}]}}`,
	}
	p := agentcli.NewStreamParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, lines)

	// When the stream ends
	calls := toolCalls(append(outputs, p.Unanswered(now)...))

	// Then the call comes out failed with no answer and its full input
	want := []factory.ToolCall{{
		Name: "Bash", Arg: string([]rune(command)[:199]) + "…", Detail: agentcli.NoAnswer, State: agentcli.ToolFailed,
		ID: "t1", Input: `{"command":"` + command + `"}`,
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
	p := agentcli.NewCodexParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, lines)

	// When the stream ends
	calls := toolCalls(append(outputs, p.Unanswered(now)...))

	// Then the command comes out failed with no answer and its full input
	want := []factory.ToolCall{{
		Name: "Bash", Arg: string([]rune(command)[:199]) + "…", Detail: agentcli.NoAnswer, State: agentcli.ToolFailed,
		ID: "item_1", Input: command,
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
	want := []factory.ToolCall{{
		Name: "Read", Arg: "a.go", Detail: "line 00 of the file", State: agentcli.ToolOK,
		ID: "t1", Input: `{"file_path":"a.go"}`, Output: result.String(),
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
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "bash -lc 'go test'", State: agentcli.ToolFailed, ID: "item_1", Input: "bash -lc 'go test'",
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
	want := []factory.ToolCall{
		{
			Name: "read_pr", Arg: `{"number":12}`, State: agentcli.ToolOK, ID: "item_1", Input: `{"number":12}`,
			Output: "PR #12\nOpen",
		},
		{
			Name: "read_issue", Arg: `{"number":3}`, State: agentcli.ToolFailed, ID: "item_2", Input: `{"number":3}`,
			Output: "no issue 3",
		},
	}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestStreamParser_KeepsTheFirstAndLast32KiBOfAToolResultOf1MiBWithTheCharactersLeftOut(t *testing.T) {
	t.Parallel()

	// Given a tool result of 1 MiB of é, two bytes each, whose last line is a test failure
	const last = "\nFAIL internal/x"
	text := strings.Repeat("é", (1<<20-len(last))/2) + last
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash",` +
			`"input":{"command":"go test ./..."}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"` +
			strings.ReplaceAll(text, "\n", `\n`) + `"}]}}`,
	}

	// When feeding the lines to a parser
	calls := feedCalls(agentcli.NewStreamParser(slog.New(slog.DiscardHandler)), lines)

	// Then the answer keeps its first and last 32 KiB on whole characters, with the characters left out between them
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	head := strings.Repeat("é", 16<<10)
	tail := strings.Repeat("é", (32<<10-len(last))/2) + last
	left := utf8.RuneCountInString(text) - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	want := head + agentcli.LeftOut(left) + tail
	if calls[0].Output != want || calls[0].OutputCut != left {
		t.Errorf("output is %d bytes with %d left out, want %d bytes with %d", len(calls[0].Output), calls[0].OutputCut,
			len(want), left)
	}
}

func TestCodexParser_KeepsTheFirstAndLast32KiBOfACommandsInput(t *testing.T) {
	t.Parallel()

	// Given a codex command of 100 KiB, whose last word is its own
	command := "echo " + strings.Repeat("x", 100<<10) + " end"
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"` + command + `",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
	}

	// When feeding the line to a codex parser
	calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

	// Then the input keeps its first and last 32 KiB with the characters left out between them
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	left := len(command) - 64<<10
	want := command[:32<<10] + agentcli.LeftOut(left) + command[len(command)-32<<10:]
	if calls[0].Input != want || calls[0].InputCut != left {
		t.Errorf("input is %d bytes with %d left out, want %d bytes with %d", len(calls[0].Input), calls[0].InputCut,
			len(want), left)
	}
}

func TestStreamParser_GivesAStartedCallAsWaitingBeforeItsResultComes(t *testing.T) {
	t.Parallel()

	// Given a claude stream with a Bash call and no result for it yet
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash",` +
			`"input":{"command":"go test ./..."}}]}}`,
	}

	// When feeding the lines to a parser
	calls := feedCalls(agentcli.NewStreamParser(slog.New(slog.DiscardHandler)), lines)

	// Then the call is there at once, waiting for its answer
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: agentcli.ToolOK, ID: "t1", Input: `{"command":"go test ./..."}`,
		Waiting: true,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_GivesAStartedCommandAsWaitingBeforeItCompletes(t *testing.T) {
	t.Parallel()

	// Given a codex stream that has started a command and not completed it
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"go test ./...",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
	}

	// When feeding the lines to a codex parser
	calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

	// Then the command is there at once, waiting for its answer
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: agentcli.ToolOK, ID: "item_1", Input: "go test ./...", Waiting: true,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestStreamParser_GivesACallWhoseResultLineWasTooLongInItsPlaceWithoutAnAnswer(t *testing.T) {
	t.Parallel()

	// Given a claude stream with a call to a.go and then one to b.go, whose result for a.go came on a line too long
	p := agentcli.NewStreamParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"Read",` +
			`"input":{"file_path":"a.go"}}]}}`,
	})

	// When the start of the too long line is skipped and the b.go call is answered after it
	outputs = append(outputs, p.Skipped([]byte(`{"type":"user","message":{"content":[{"type":"tool_result",`+
		`"tool_use_id":"a","content":"aaaa`), now)...)
	outputs = append(outputs, feedOutputs(p, []string{
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"b","name":"Read",` +
			`"input":{"file_path":"b.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"package b"}]}}`,
	})...)
	outputs = append(outputs, p.Unanswered(now)...)

	// Then a.go comes first, answered but with its answer not kept, and b.go after it
	want := []factory.ToolCall{
		{
			Name: "Read", Arg: "a.go", Detail: agentcli.AnswerOverLineLimit, State: agentcli.ToolOK, ID: "a",
			Input: `{"file_path":"a.go"}`,
		},
		{
			Name: "Read", Arg: "b.go", Detail: "package b", State: agentcli.ToolOK, ID: "b",
			Input: `{"file_path":"b.go"}`, Output: "package b",
		},
	}
	if diff := cmp.Diff(want, toolCalls(outputs)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_AnswersACommandWhoseCompletedLineWasTooLongWithoutItsOutput(t *testing.T) {
	t.Parallel()

	// Given a codex stream that started a command
	p := agentcli.NewCodexParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, []string{
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"cat big",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
	})

	// When the start of its too long completed line is skipped and the stream ends
	outputs = append(outputs, p.Skipped([]byte(`{"type":"item.completed","item":{"id":"item_1",`+
		`"type":"command_execution","command":"cat big","aggregated_output":"aaaa`), now)...)
	outputs = append(outputs, p.Unanswered(now)...)

	// Then the command is answered, with its answer not kept, rather than failed for want of an answer
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "cat big", Detail: agentcli.AnswerOverLineLimit, State: agentcli.ToolOK, ID: "item_1",
		Input: "cat big",
	}}
	if diff := cmp.Diff(want, toolCalls(outputs)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestStreamParser_GivesACallWithoutAnIDAsNotWaitingAndNoAnswerForItAtTheEnd(t *testing.T) {
	t.Parallel()

	// Given a claude stream with a Bash call that has no id
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","name":"Bash",` +
			`"input":{"command":"go test ./..."}}]}}`,
	}
	p := agentcli.NewStreamParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, lines)

	// When the stream ends
	unanswered := p.Unanswered(now)

	// Then the call is given as not waiting, and no answer without an id comes for it
	want := []factory.ToolCall{{
		Name: "Bash", Arg: "go test ./...", State: agentcli.ToolOK, Input: `{"command":"go test ./..."}`,
	}}
	if diff := cmp.Diff(want, toolCalls(outputs)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
	if len(unanswered) != 0 {
		t.Errorf("unanswered = %+v, want none", unanswered)
	}
}

func TestCodexParser_GivesACommandWithoutAnIDAsNotWaitingAndNoAnswerForItAtTheEnd(t *testing.T) {
	t.Parallel()

	// Given a codex stream that has started a command that has no id
	lines := []string{
		`{"type":"item.started","item":{"type":"command_execution","command":"go test ./...",` +
			`"aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
	}
	p := agentcli.NewCodexParser(slog.New(slog.DiscardHandler))
	outputs := feedOutputs(p, lines)

	// When the stream ends
	unanswered := p.Unanswered(now)

	// Then the command is given as not waiting, and no answer without an id comes for it
	want := []factory.ToolCall{{Name: "Bash", Arg: "go test ./...", State: agentcli.ToolOK, Input: "go test ./..."}}
	if diff := cmp.Diff(want, toolCalls(outputs)); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
	if len(unanswered) != 0 {
		t.Errorf("unanswered = %+v, want none", unanswered)
	}
}

func TestCodexParser_KeepsAnMCPCallsStructuredContentWhenItHasNoText(t *testing.T) {
	t.Parallel()

	// Given a read_pr call that completed with structured content only
	lines := []string{
		`{"type":"item.started","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx","tool":"read_pr",` +
			`"arguments":{"number":12},"result":null,"error":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"schematicx","tool":"read_pr",` +
			`"arguments":{"number":12},"result":{"content":[],"structured_content":{"number":12,"state":"open"}},` +
			`"error":null,"status":"completed"}}`,
	}

	// When feeding the lines to a codex parser
	calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

	// Then the call's answer is the structured content as JSON
	want := []factory.ToolCall{{
		Name: "read_pr", Arg: `{"number":12}`, State: agentcli.ToolOK, ID: "item_1", Input: `{"number":12}`,
		Output: `{"number":12,"state":"open"}`,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}

func TestCodexParser_KeepsTheBlocksOfAnMCPResultThatAreNotTextAsJSON(t *testing.T) {
	t.Parallel()

	const image = `{"type":"image","data":"iVBORw0KGgo=","mimeType":"image/png"}`
	const resource = `{"type":"resource","resource":{"uri":"file:///log.txt","text":"FAIL"}}`
	for _, tt := range []struct{ name, result, want string }{
		{"only an image", `{"content":[` + image + `],"structured_content":null}`, image},
		{
			"text and a resource", `{"content":[{"type":"text","text":"1 log"},` + resource + `],"structured_content":null}`,
			"1 log\n" + resource,
		},
		{
			"an image and structured content", `{"content":[` + image + `],"structured_content":{"width":2}}`,
			image + "\n" + `{"width":2}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a screenshot call that completed with the result
			lines := []string{`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"browser",` +
				`"tool":"screenshot","arguments":{},"result":` + tt.result + `,"error":null,"status":"completed"}}`}

			// When feeding the line to a codex parser
			calls := feedCalls(agentcli.NewCodexParser(slog.New(slog.DiscardHandler)), lines)

			// Then the call's answer holds every block
			if len(calls) != 1 || calls[0].Output != tt.want {
				t.Errorf("calls = %+v, want one with the answer %q", calls, tt.want)
			}
		})
	}
}

func TestStreamParser_KeepsAnImageOfAToolResultAsJSONAndOutOfItsDetail(t *testing.T) {
	t.Parallel()

	// Given a claude Read call whose result is an image
	const image = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`
	lines := []string{
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Read",` +
			`"input":{"file_path":"a.png"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[` + image + `]}]}}`,
	}

	// When feeding the lines to a claude parser
	calls := feedCalls(agentcli.NewStreamParser(slog.New(slog.DiscardHandler)), lines)

	// Then the call's answer is the image's JSON and its detail is empty
	want := []factory.ToolCall{{
		Name: "Read", Arg: "a.png", State: agentcli.ToolOK, ID: "t1", Input: `{"file_path":"a.png"}`, Output: image,
	}}
	if diff := cmp.Diff(want, calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
}
