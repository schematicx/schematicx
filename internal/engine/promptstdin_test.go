package engine_test

import (
	"slices"
	"strings"
	"testing"
)

// madeUpWord is a word no prompt or argument holds unless it comes from the issue.
const madeUpWord = "quarvelnix"

// holdsWord reports whether an argument of args holds madeUpWord.
func holdsWord(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, madeUpWord) })
}

func TestRunOnce_KeepsTheIssueOutOfClaudesArgumentsAtTheFirstAndResumedTurn(t *testing.T) {
	t.Parallel()

	// Given an issue that holds a made-up word, and a claude that skips finish on its first turn and is resumed
	f := newFixtureWithBody(t, "", "The save button says "+madeUpWord+".")
	stream := "cat '" + testdataPath(t, "success.jsonl") + "'"
	starts := countingClaude(t, f.engine, stream, "finish_ok\n"+stream)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude got the word on stdin at the first turn, and neither turn's arguments hold it
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("claude was started %d times, want 2", len(calls))
	}
	if !strings.Contains(calls[0].prompt, madeUpWord) {
		t.Errorf("first prompt lacks %q", madeUpWord)
	}
	for i, call := range calls {
		if holdsWord(call.args) {
			t.Errorf("claude start %d args = %q, want none holding %q", i+1, call.args, madeUpWord)
		}
	}
}

func TestRunOnce_KeepsTheIssueOutOfCodexsArgumentsAtTheFirstAndResumedTurn(t *testing.T) {
	// Given an issue that holds a made-up word, and a codex station whose codex skips finish on its first start
	f := newFixtureWithBody(t, "", "The save button says "+madeUpWord+".")
	codexStation(f, "")
	starts := countingCodex(t, `[ "$n" -gt 1 ] && finish_ok
`+codexStream(t))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex got the word on stdin at the first start, and neither start's arguments hold it
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	if !strings.Contains(calls[0].stdin, madeUpWord) {
		t.Errorf("first stdin lacks %q", madeUpWord)
	}
	for i, call := range calls {
		if holdsWord(call.args) {
			t.Errorf("codex start %d args = %q, want none holding %q", i+1, call.args, madeUpWord)
		}
	}
}

func TestRunOnce_GivesClaudeAWholePromptBeyondTheLimitOfOneArgument(t *testing.T) {
	t.Parallel()

	// Given an issue of 600 KiB, over Linux's 32-page limit on one argument even with 16 KiB pages, and a recording claude
	body := strings.Repeat("The save button has no label. ", 600<<10/30)
	f := newFixtureWithBody(t, "", body)
	called := recordClaude(t, f.engine)

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude started and its prompt holds the whole issue
	if !strings.Contains(called().prompt, body) {
		t.Errorf("prompt of %d bytes lacks the issue of %d bytes", len(called().prompt), len(body))
	}
}
