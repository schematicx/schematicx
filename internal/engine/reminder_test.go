package engine_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// reminderPrompt is the prompt of the reminder turn an agent gets when it ends its turn without calling finish.
const reminderPrompt = "You ended your turn without calling `finish`, so your work has not been handed on. " +
	"If the work is done, call `finish` now, as the How to finish section says. " +
	"If you cannot do it, end your turn with one message that starts with \"I stopped:\" and gives the reason."

// countingClaude puts a claude on PATH that records its working dir, arguments and stdin for each start, then runs the
// script for that start: first on the first start, then on every later one. It returns a reader of the starts.
func countingClaude(t *testing.T, eng *engine.Engine, first, then string) func() []claudeCall {
	t.Helper()
	out := t.TempDir()
	fakeClaudeScript(t, eng, `n=$(( $(ls '`+out+`' | wc -l) / 2 + 1 ))
{ pwd -P; for a in "$@"; do printf '%s\0' "$a"; done; } > '`+out+`/'$n
printf '%s' "$prompt" > '`+out+`/'$n.prompt
if [ "$n" -eq 1 ]; then
`+first+`
else
`+then+`
fi`)
	return func() []claudeCall {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(out, "*.prompt"))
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
			calls[i] = claudeCall{
				dir: dir, args: strings.Split(strings.TrimSuffix(args, "\x00"), "\x00"),
				prompt: readFile(t, filepath.Join(out, strconv.Itoa(i+1)+".prompt")),
			}
		}
		return calls
	}
}

func TestRunOnce_GivesAnAgentThatNeverCallsFinishOneReminderTurnThenFailsTheRun(t *testing.T) {
	t.Parallel()

	// Given a claude that prints the successful stream and exits 0 without calling finish, every time it is started
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "success.jsonl") + "'"
	starts := countingClaude(t, f.engine, stream, stream)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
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
	if got := second.prompt; got != reminderPrompt {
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
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_EndsTheRunDoneWhenTheAgentCallsFinishOnTheReminderTurn(t *testing.T) {
	t.Parallel()

	// Given a claude that skips finish on its first start and calls it on the next
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "success.jsonl") + "'"
	countingClaude(t, f.engine, stream, "finish_ok\n"+stream)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunDone {
		t.Fatalf("run = %+v, want done", d.Run)
	}
}

func TestRunOnce_FailsWithTheAgentsMessageWithoutAReminderWhenItStartsWithIStopped(t *testing.T) {
	t.Parallel()

	// Given a claude whose last message starts with "I stopped:" and that does not call finish
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "stopped.jsonl") + "'"
	starts := countingClaude(t, f.engine, stream, stream)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude was started once and the run failed with that message
	if n := len(starts()); n != 1 {
		t.Errorf("claude was started %d times, want 1", n)
	}
	d := detail(t, f.store)
	want := "I stopped: the issue names a file that is not in the repository."
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_GivesNoReminderToAFirstTurnThatHangsPastTheTimeLimit(t *testing.T) {
	t.Parallel()

	// Given a station with a time limit of 2s and a claude that hangs on its first start
	f := newFixture(t, "")
	f.engine.Definition.Current().Factories[0].Stations[0].TimeLimit = 2 * time.Second
	starts := countingClaude(t, f.engine, "exec sleep 30", "finish_ok\ncat '"+testdataPath(t, "success.jsonl")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude was started once and the run failed at the time limit
	if n := len(starts()); n != 1 {
		t.Errorf("claude was started %d times, want 1", n)
	}
	d := detail(t, f.store)
	want := "stopped at the time limit of 2s"
	if d.Run == nil || d.Run.Status != factory.RunFailed || d.Run.FailureReason != want {
		t.Fatalf("run = %+v, want failed with %q", d.Run, want)
	}
}

func TestRunOnce_StoresTheTokensOfBothTurnsWhenTheAgentGetsAReminder(t *testing.T) {
	t.Parallel()

	// Given a claude that prints the stream with tool calls, of 1200 input and 210 output tokens, and never calls finish
	f := newFixture(t, "")
	stream := "cat '" + testdataPath(t, "tools.jsonl") + "'"
	countingClaude(t, f.engine, stream, stream)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds the tokens of both turns
	d := detail(t, f.store)
	if d.Run == nil || d.Run.InputTokens != 2400 || d.Run.OutputTokens != 420 {
		t.Errorf("run = %+v, want 2400 input and 420 output tokens", d.Run)
	}
}

func TestRunOnce_StoresEachKindOfTokensOfBothTurnsApartWhenTheAgentGetsAReminder(t *testing.T) {
	t.Parallel()

	// Given a claude that skips finish on its first start and calls it on the next, each turn's result reporting
	// 10 input, 20 cache creation, 30 cache read and 40 output tokens
	f := newFixture(t, "")
	result := `echo '{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"s1",` +
		`"usage":{"input_tokens":10,"cache_creation_input_tokens":20,"cache_read_input_tokens":30,"output_tokens":40}}'`
	countingClaude(t, f.engine, result, "finish_ok\n"+result)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run's row holds each kind summed over both turns, none folded into another
	r := detail(t, f.store).Run
	if r == nil {
		t.Fatal("no run")
	}
	got := [4]int64{r.InputTokens, r.CacheCreationTokens, r.CacheReadTokens, r.OutputTokens}
	if diff := cmp.Diff([4]int64{20, 40, 60, 80}, got); diff != "" {
		t.Errorf("input, cache creation, cache read, output (-want +got):\n%s", diff)
	}
}
