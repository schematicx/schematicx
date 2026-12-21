package run_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/run/fakeclaude"
)

// Recreates the resume cases of the old engine's CodexStationLauncherTest at 723c29a5.

// countingCodex puts a codex first on PATH that records the arguments and stdin of each of its starts, then runs
// script, in which $n is the start's number from 1 and $resume the thread it resumes. It returns a reader of the starts.
func countingCodex(t *testing.T, script string) func() []codexCall {
	t.Helper()
	out := t.TempDir()
	dir := t.TempDir()
	body := "#!/bin/sh\n" + fakeclaude.CodexHeader(t, "") + `n=$(( $(ls '` + out + `' | wc -l) / 2 + 1 ))
for a in "$@"; do printf '%s\0' "$a"; done > '` + out + `/'$n.args
printf '%s' "$prompt" > '` + out + `/'$n.stdin
` + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []codexCall {
		t.Helper()
		var calls []codexCall
		for n := 1; ; n++ {
			args, err := os.ReadFile(filepath.Join(out, strconv.Itoa(n)+".args"))
			if os.IsNotExist(err) {
				return calls
			}
			if err != nil {
				t.Fatal(err)
			}
			stdin := readFile(t, filepath.Join(out, strconv.Itoa(n)+".stdin"))
			calls = append(calls, codexCall{
				args: strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00"), stdin: stdin,
			})
		}
	}
}

// codexStream prints the recorded codex stream of testdata/codex/success.jsonl.
func codexStream(t *testing.T) string {
	t.Helper()
	return "cat '" + testdataPath(t, "codex/success.jsonl") + "'"
}

// resumesThread reports whether args end by resuming thread with the prompt on stdin.
func resumesThread(args []string, thread string) bool {
	return len(args) >= 3 && slices.Equal(args[len(args)-3:], []string{"resume", thread, "-"})
}

func TestRunOnce_ResumesACodexThreadWithTheFinishReminderAndEndsDoneWhenItCallsFinish(t *testing.T) {
	// Given a codex station whose codex skips finish on its first start and calls it on the next
	f := newFixture(t, "")
	codexStation(f, "")
	starts := countingCodex(t, `[ "$n" -gt 1 ] && finish_ok
`+codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex was started twice, the second time resuming the first turn's thread with the reminder on stdin, and
	// the run is done
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	if !resumesThread(calls[1].args, codexThread) {
		t.Errorf("second codex args = %q, want them to end resume %s -", calls[1].args, codexThread)
	}
	if calls[1].stdin != reminderPrompt {
		t.Errorf("second codex stdin = %q, want the reminder %q", calls[1].stdin, reminderPrompt)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestRunOnce_StoresTheSumOfBothCodexTurnsUsageWhenTheAgentGetsAReminder(t *testing.T) {
	// Given a codex station whose codex skips finish on its first start and calls it on the next, each turn using
	// 24763 input tokens, 24448 of them cached, and 122 output
	f := newFixture(t, "")
	codexStation(f, "")
	countingCodex(t, `[ "$n" -gt 1 ] && finish_ok
`+codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run holds the uncached input, cache read and output of both turns
	r := detail(t, f.store).Run
	if r == nil {
		t.Fatal("no run")
	}
	got := []int64{r.InputTokens, r.CacheReadTokens, r.OutputTokens}
	want := []int64{2 * (24763 - 24448), 2 * 24448, 2 * 122}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("input, cache read, output (-want +got):\n%s", diff)
	}
}

func TestRunOnce_FailsACodexRunWhoseReminderTurnAlsoSkipsFinish(t *testing.T) {
	// Given a codex station whose codex never calls finish
	f := newFixture(t, "")
	codexStation(f, "")
	starts := countingCodex(t, codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex was started twice and the run failed for want of finish
	if n := len(starts()); n != 2 {
		t.Errorf("codex was started %d times, want 2", n)
	}
	want := "the agent ended its turn without calling finish"
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Failed || r.FailureReason != want {
		t.Errorf("run = %+v, want failed with %q", r, want)
	}
}

func TestReply_ResumesTheCodexThreadWithTheReplyOnStdin(t *testing.T) {
	// Given a codex station listing ask_person whose codex names its thread and asks the person on its first start,
	// and calls finish on the next
	f := newFixture(t, "")
	codexStation(f, "")
	withAskPerson(f)
	stream := testdataPath(t, "codex/success.jsonl")
	starts := countingCodex(t, `sed -n 1p '`+stream+`'
if [ "$n" -eq 1 ]; then tool ask_person '{"question":"Which colour?"}'; else finish_ok; fi
sed -n '$p' '`+stream+`'`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex resumed the thread with the reply on stdin, and the run is done
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	if !resumesThread(calls[1].args, codexThread) {
		t.Errorf("resumed codex args = %q, want them to end resume %s -", calls[1].args, codexThread)
	}
	if want := "<person_reply>\nBlue\n</person_reply>"; !strings.Contains(calls[1].stdin, want) {
		t.Errorf("resumed codex stdin = %q, want it to hold %q", calls[1].stdin, want)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestReply_RunsAFreshCodexExecWithTheReplyWhenTheRunHasNoThread(t *testing.T) {
	// Given a codex station listing ask_person whose codex asks the person without naming a thread on its first start,
	// and calls finish on the next
	f := newFixture(t, "")
	codexStation(f, "")
	withAskPerson(f)
	stream := testdataPath(t, "codex/success.jsonl")
	starts := countingCodex(t, `if [ "$n" -eq 1 ]; then tool ask_person '{"question":"Which colour?"}'; else finish_ok; fi
sed -n '$p' '`+stream+`'`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex ran a fresh exec without resume and with the reply on stdin, and the run is done
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	args := calls[1].args
	if diff := cmp.Diff(wantCodexArgs(codexMCPURL(t, args), ""), args); diff != "" {
		t.Errorf("second codex args (-want +got):\n%s", diff)
	}
	if want := "<person_reply>\nBlue\n</person_reply>"; !strings.Contains(calls[1].stdin, want) {
		t.Errorf("second codex stdin = %q, want it to hold %q", calls[1].stdin, want)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestSpawn_RunsASpawnAtACodexStationOnCodex(t *testing.T) {
	// Given G-1 at build, a claude station that may spawn at review, a codex review station, a claude build agent that
	// spawns a review and finishes, and a codex that finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.Definition.Current().Factories[0].Model = ""
	f.runner.Definition.Current().Factories[0].Stations[1].Provider = definition.ProviderCodex
	fakeClaudeStream(t, "success.jsonl", "tool spawn '"+spawnArgs+"'\nfinish_ok")
	starts := countingCodex(t, "finish '"+approvedArgs+"'\n"+codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then codex ran once with its own argv and the spawned prompt on stdin, and the spawned run is done on codex
	calls := starts()
	if len(calls) != 1 {
		t.Fatalf("codex was started %d times, want 1", len(calls))
	}
	args := calls[0].args
	if diff := cmp.Diff(wantCodexArgs(codexMCPURL(t, args), ""), args); diff != "" {
		t.Errorf("codex args (-want +got):\n%s", diff)
	}
	if !strings.Contains(calls[0].stdin, "<spawn_message>") {
		t.Errorf("codex stdin = %q, want the spawned prompt", calls[0].stdin)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[1].Status != run.Done || runs[1].Provider != definition.ProviderCodex {
		t.Errorf("runs = %+v, want a done spawned run on codex", runs)
	}
}

func TestWait_ResumesACodexSpawnersThreadWithTheSpawnResults(t *testing.T) {
	// Given G-1 at a codex build station that may spawn at a codex review station, a build agent that spawns a review
	// and waits, then finishes when resumed, and a review agent that finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.Definition.Current().Factories[0].Model = ""
	for i := range f.runner.Definition.Current().Factories[0].Stations {
		f.runner.Definition.Current().Factories[0].Stations[i].Provider = definition.ProviderCodex
	}
	starts := countingCodex(t, `case "$prompt" in
*'<spawn_message>'*) finish '`+approvedArgs+`' ;;
*) if [ -n "$resume" ]; then finish_ok; else tool spawn '`+labelSpawnArgs+`'; tool wait '{}'; fi ;;
esac
`+codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the third codex start resumed the build agent's thread with the review's result on stdin, and Build is done
	calls := starts()
	if len(calls) != 3 {
		t.Fatalf("codex was started %d times, want 3", len(calls))
	}
	if !resumesThread(calls[2].args, codexThread) {
		t.Errorf("woken codex args = %q, want them to end resume %s -", calls[2].args, codexThread)
	}
	wantResults := resultsIntro + "Station: review\nTitle: Review the label\nOutcome: approved\nBranch: none\n" +
		"Summary: The label reads well.\n</spawn_results>"
	if diff := cmp.Diff(wantResults, calls[2].stdin); diff != "" {
		t.Errorf("woken codex stdin (-want +got):\n%s", diff)
	}
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[0].Status != run.Done {
		t.Errorf("runs = %+v, want build done", runs)
	}
}

func TestReply_AddsTheResumedCodexTurnsCacheReadToTheParkedTurns(t *testing.T) {
	// Given a codex station listing ask_person whose codex asks the person on its first start and calls finish on the
	// next, each turn reading 24448 cached input tokens
	f := newFixture(t, "")
	codexStation(f, "")
	withAskPerson(f)
	stream := testdataPath(t, "codex/success.jsonl")
	countingCodex(t, `sed -n 1p '`+stream+`'
if [ "$n" -eq 1 ]; then tool ask_person '{"question":"Which colour?"}'; else finish_ok; fi
sed -n '$p' '`+stream+`'`)
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run's cache read is both turns'
	if r := detail(t, f.store).Run; r == nil || r.CacheReadTokens != 2*24448 {
		t.Errorf("run = %+v, want cache read %d", r, 2*24448)
	}
}

func TestWait_AddsTheWokenCodexSpawnersCacheReadToItsEarlierTurns(t *testing.T) {
	// Given G-1 at a codex build station that spawns a review and waits, then finishes when woken, each of its turns
	// reading 24448 cached input tokens
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.Definition.Current().Factories[0].Model = ""
	for i := range f.runner.Definition.Current().Factories[0].Stations {
		f.runner.Definition.Current().Factories[0].Stations[i].Provider = definition.ProviderCodex
	}
	countingCodex(t, `case "$prompt" in
*'<spawn_message>'*) finish '`+approvedArgs+`' ;;
*) if [ -n "$resume" ]; then finish_ok; else tool spawn '`+labelSpawnArgs+`'; tool wait '{}'; fi ;;
esac
`+codexStream(t))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run's cache read is both its turns'
	if runs := runsOfG1(t, f); len(runs) != 2 || runs[0].CacheReadTokens != 2*24448 {
		t.Errorf("runs = %+v, want build's cache read %d", runs, 2*24448)
	}
}

func TestRunOnce_RunsAFreshCodexExecWithThePromptAndTheReminderWhenTheTurnNamedNoThread(t *testing.T) {
	// Given a codex station whose codex completes a turn without naming a thread or calling finish on its first
	// start, and calls finish on the next
	f := newFixture(t, "")
	codexStation(f, "")
	stream := testdataPath(t, "codex/success.jsonl")
	starts := countingCodex(t, `[ "$n" -gt 1 ] && finish_ok
sed -n '$p' '`+stream+`'`)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second start was a fresh exec whose stdin is the first prompt followed by the reminder, and the run is
	// done
	calls := starts()
	if len(calls) != 2 {
		t.Fatalf("codex was started %d times, want 2", len(calls))
	}
	if diff := cmp.Diff(wantCodexArgs(codexMCPURL(t, calls[1].args), ""), calls[1].args); diff != "" {
		t.Errorf("second codex args (-want +got):\n%s", diff)
	}
	if want := calls[0].stdin + "\n\n" + reminderPrompt; calls[1].stdin != want {
		t.Errorf("second codex stdin = %q, want %q", calls[1].stdin, want)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestRetry_ResumesTheFailedCodexRunsThreadWithTheNormalPrompt(t *testing.T) {
	// Given a codex station whose codex names its thread and skips finish on its first two starts, failing the run,
	// and calls finish on the next
	f := newFixture(t, "")
	codexStation(f, "")
	starts := countingCodex(t, `[ "$n" -gt 2 ] && finish_ok
`+codexStream(t))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Failed {
		t.Fatalf("run = %+v, want failed", r)
	}

	// When the person retries the work item and the runner runs once
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retry's codex resumed the failed run's thread with the prompt the first start got, and the run is done
	calls := starts()
	if len(calls) != 3 {
		t.Fatalf("codex was started %d times, want 3", len(calls))
	}
	if !resumesThread(calls[2].args, codexThread) {
		t.Errorf("retry's codex args = %q, want them to end resume %s -", calls[2].args, codexThread)
	}
	if calls[2].stdin != calls[0].stdin {
		t.Errorf("retry's codex stdin = %q, want the first prompt %q", calls[2].stdin, calls[0].stdin)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}

func TestRetry_ResumesTheCarriedThreadWithTheReminderWhenTheRetrysTurnNamesNone(t *testing.T) {
	// Given a codex run in a named thread that failed for want of finish, and a codex whose third start completes a
	// turn without naming a thread or calling finish, and whose fourth calls finish
	f := newFixture(t, "")
	codexStation(f, "")
	stream := testdataPath(t, "codex/success.jsonl")
	starts := countingCodex(t, `case "$n" in
1|2) cat '`+stream+`' ;;
3) sed -n '$p' '`+stream+`' ;;
*) finish_ok; cat '`+stream+`' ;;
esac`)
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// When the person retries the work item and the runner runs once
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the retry's reminder resumed the carried thread with only the reminder on stdin, and the run is done
	calls := starts()
	if len(calls) != 4 {
		t.Fatalf("codex was started %d times, want 4", len(calls))
	}
	if !resumesThread(calls[3].args, codexThread) {
		t.Errorf("reminder's codex args = %q, want them to end resume %s -", calls[3].args, codexThread)
	}
	if calls[3].stdin != reminderPrompt {
		t.Errorf("reminder's codex stdin = %q, want the reminder %q", calls[3].stdin, reminderPrompt)
	}
	if r := detail(t, f.store).Run; r == nil || r.Status != run.Done {
		t.Errorf("run = %+v, want done", r)
	}
}
