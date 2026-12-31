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

func TestReply_KeepsTheIssueAndTheReplyOutOfClaudesArgumentsAtTheFirstAndResumedTurn(t *testing.T) {
	t.Parallel()

	// Given an issue that holds a made-up word, at a station listing ask_person, whose claude asks the person on its
	// first start and calls finish when resumed, and a person's reply that holds the word too
	f := newFixtureWithBody(t, "", "The save button says "+madeUpWord+".")
	withAskPerson(f)
	stream := testdataPath(t, "success.jsonl")
	starts := countingClaude(t, f.engine,
		"sed -n 1p '"+stream+"'\ntool ask_person '{\"question\":\"Which word?\"}'\nsed -n 3p '"+stream+"'",
		"finish_ok\ncat '"+stream+"'")
	parkG1(t, f)

	// When the person replies and the engine runs once
	if err := f.engine.Reply(t.Context(), "G", 1, "implement", 1, "Keep "+madeUpWord+".", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then claude got the word on stdin at the first and the resumed turn, and neither turn's arguments hold it
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("claude was started %d times, want 2", len(calls))
	}
	if !slices.Contains(calls[1].args, "--resume") {
		t.Errorf("second claude args = %q, want a --resume", calls[1].args)
	}
	for i, call := range calls {
		if !strings.Contains(call.prompt, madeUpWord) {
			t.Errorf("claude start %d prompt lacks %q", i+1, madeUpWord)
		}
		if holdsWord(call.args) {
			t.Errorf("claude start %d args = %q, want none holding %q", i+1, call.args, madeUpWord)
		}
	}
}

func TestReply_KeepsTheIssueAndTheReplyOutOfCodexsArgumentsAtTheFirstAndResumedTurn(t *testing.T) {
	// Given an issue that holds a made-up word, at a codex station listing ask_person, whose codex asks the person on
	// its first start and calls finish when resumed, and a person's reply that holds the word too
	f := newFixtureWithBody(t, "", "The save button says "+madeUpWord+".")
	codexStation(f, "")
	withAskPerson(f)
	stream := testdataPath(t, "codex/success.jsonl")
	starts := countingCodex(t, `sed -n 1p '`+stream+`'
if [ "$n" -eq 1 ]; then tool ask_person '{"question":"Which word?"}'; else finish_ok; fi
sed -n '$p' '`+stream+`'`)
	parkG1(t, f)

	// When the person replies and the engine runs once
	if err := f.engine.Reply(t.Context(), "G", 1, "implement", 1, "Keep "+madeUpWord+".", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex got the word on stdin at the first and the resumed start, and neither start's arguments hold it
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	if !resumesThread(calls[1].args) {
		t.Errorf("second codex args = %q, want them to end resume %s -", calls[1].args, codexThread)
	}
	for i, call := range calls {
		if !strings.Contains(call.stdin, madeUpWord) {
			t.Errorf("codex start %d stdin lacks %q", i+1, madeUpWord)
		}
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
