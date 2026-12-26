package run_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// onProvider makes station name of f's factory run on provider, read-only.
func onProvider(f fixture, name, provider string) {
	factory := &f.runner.Definition.Current().Factories[0]
	factory.Model = ""
	for i := range factory.Stations {
		if factory.Stations[i].Name == name {
			factory.Stations[i].Provider = provider
			factory.Stations[i].Tools = []definition.Tool{{Name: "Read"}}
		}
	}
}

// codexScripts is a countingCodex script whose nth start runs the nth script, then prints the recorded stream.
func codexScripts(t *testing.T, scripts ...string) string {
	t.Helper()
	var cases strings.Builder
	cases.WriteString("case $n in\n")
	for i, s := range scripts {
		cases.WriteString(strconv.Itoa(i+1) + ")\n" + s + "\n;;\n")
	}
	return cases.String() + "esac\n" + codexStream(t)
}

// refusesThread is a fake codex start that, resuming a thread, exits 1 as codex does for a thread it no longer has,
// and otherwise runs then.
func refusesThread(then string) string {
	return `if [ -n "$resume" ]; then
  echo "Error: thread not found: $resume" >&2
  exit 1
fi
` + then
}

func TestRunOnce_AReturnVisitToACodexResumeStationResumesItsThreadWithTheHandoffOnStdin(t *testing.T) {
	// Given G-1 at a context: resume codex build station whose codex review sends it back once
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	onProvider(f, "review", definition.ProviderCodex)
	starts := countingCodex(t, codexScripts(t, sentBackOnce()...))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build resumes the first build's thread with the handoff and finish section on stdin, without
	// build's prompt
	calls := starts()
	if len(calls) != 4 {
		t.Fatalf("codex started %d times, want 4", len(calls))
	}
	second := calls[2]
	if !resumesThread(second.args) {
		t.Errorf("second build's args = %q, want them to end resume %s -", second.args, codexThread)
	}
	for _, want := range []string{"<handoff>", "The previous agent, at Review", "## How to finish"} {
		if !strings.Contains(second.stdin, want) {
			t.Errorf("second build's stdin lacks %q:\n%s", want, second.stdin)
		}
	}
	if strings.Contains(second.stdin, "At station build.") {
		t.Errorf("second build's stdin holds the station's prompt:\n%s", second.stdin)
	}
}

func TestRunOnce_AReturnVisitWhoseCodexThreadIsGoneRunsAFreshExecWithTheFullPrompt(t *testing.T) {
	// Given G-1 at a context: resume codex build station whose codex review sends it back once, and a codex that
	// refuses to resume the second build's thread but finishes in a fresh exec
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	onProvider(f, "review", definition.ProviderCodex)
	starts := countingCodex(t, codexScripts(t, "finish_ok", finishWith("changes"), refusesThread("finish_ok"),
		refusesThread("finish_ok"), finishWith("pass")))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build ends done after a fresh exec with the full prompt, and its history holds the fallback event
	calls := starts()
	if len(calls) != 5 {
		t.Fatalf("codex started %d times, want 5", len(calls))
	}
	if !resumesThread(calls[2].args) {
		t.Errorf("second build's first args = %q, want them to end resume %s -", calls[2].args, codexThread)
	}
	fallback := calls[3]
	if slices.Contains(fallback.args, "resume") {
		t.Errorf("fallback's args = %q, want no resume", fallback.args)
	}
	for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
		if !strings.Contains(fallback.stdin, want) {
			t.Errorf("fallback's stdin lacks %q:\n%s", want, fallback.stdin)
		}
	}
	build := secondBuildRun(t, f)
	if build.Status != run.Done {
		t.Errorf("second build = %s (%q), want done", build.Status, build.FailureReason)
	}
	if events := runEvents(t, f, build.ID); !slices.Contains(events, run.EventSessionNotResumed) {
		t.Errorf("second build's events = %v, want one %s", events, run.EventSessionNotResumed)
	}
}

func TestRunOnce_AReturnVisitToAStationNowOnCodexStartsAFreshExecWhenItsEarlierVisitRanOnClaude(t *testing.T) {
	// Given G-1 at a context: resume build station whose earlier visit ran on claude, a review that failed, and
	// build then moved to codex before the review was retried and sent G-1 back
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	recordedClaude(t, f.runner, "finish_ok", "exit 1", finishWith("changes"), finishWith("pass"))
	starts := countingCodex(t, "finish_ok\n"+codexStream(t))
	runOnce(t, f.runner)
	onProvider(f, "build", definition.ProviderCodex)
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the runner runs once more
	runOnce(t, f.runner)

	// Then the second build ran a fresh codex exec with the full prompt
	calls := starts()
	if len(calls) != 1 {
		t.Fatalf("codex started %d times, want 1", len(calls))
	}
	if slices.Contains(calls[0].args, "resume") {
		t.Errorf("second build's args = %q, want no resume", calls[0].args)
	}
	for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
		if !strings.Contains(calls[0].stdin, want) {
			t.Errorf("second build's stdin lacks %q:\n%s", want, calls[0].stdin)
		}
	}
}

func TestRunOnce_AReturnVisitToAStationNowOnClaudeStartsFreshWhenItsEarlierVisitRanOnCodex(t *testing.T) {
	// Given G-1 at a context: resume build station whose earlier visit ran on codex, a claude review that failed,
	// and build then moved to claude before the review was retried and sent G-1 back
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	countingCodex(t, "finish_ok\n"+codexStream(t))
	starts := recordedClaude(t, f.runner, "exit 1", finishWith("changes"), "finish_ok", finishWith("pass"))
	runOnce(t, f.runner)
	onProvider(f, "build", definition.ProviderClaude)
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// When the runner runs once more
	runOnce(t, f.runner)

	// Then the second build's claude got no --resume and the full prompt
	got := starts()
	if len(got) != 4 {
		t.Fatalf("claude started %d times, want 4", len(got))
	}
	second := got[2]
	if second.resume != "" {
		t.Errorf("second build's --resume = %q, want none", second.resume)
	}
	for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
		if !strings.Contains(second.prompt, want) {
			t.Errorf("second build's prompt lacks %q:\n%s", want, second.prompt)
		}
	}
}

func TestRunOnce_AReturnVisitToACodexResumeStationGetsTheStationsCurrentPromptOnStdinWhenItChanged(t *testing.T) {
	// Given G-1 at a context: resume codex build station whose codex review sends it back once, and build's prompt
	// changed in the definition before the return visit starts
	f := newFixtureWithChangedBuildPrompt(t)
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	onProvider(f, "review", definition.ProviderCodex)
	starts := countingCodex(t, codexScripts(t, sentBackOnce()...))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build resumes the thread with the current prompt on stdin, saying it replaces the earlier one
	calls := starts()
	if len(calls) != 4 {
		t.Fatalf("codex started %d times, want 4", len(calls))
	}
	second := calls[2]
	if !resumesThread(second.args) {
		t.Errorf("second build's args = %q, want them to end resume %s -", second.args, codexThread)
	}
	for _, want := range []string{replacesEarlier, changedBuildPrompt} {
		if !strings.Contains(second.stdin, want) {
			t.Errorf("second build's stdin lacks %q:\n%s", want, second.stdin)
		}
	}
}

func TestRunOnce_AReturnVisitToACodexResumeStationLeavesTheStationPromptOutWhenItDidNotChange(t *testing.T) {
	// Given G-1 at a context: resume codex build station whose codex review sends it back once, build's prompt unchanged
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	onProvider(f, "review", definition.ProviderCodex)
	starts := countingCodex(t, codexScripts(t, sentBackOnce()...))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build resumes the thread without the station's prompt on stdin
	calls := starts()
	if len(calls) != 4 {
		t.Fatalf("codex started %d times, want 4", len(calls))
	}
	second := calls[2]
	if !resumesThread(second.args) {
		t.Errorf("second build's args = %q, want them to end resume %s -", second.args, codexThread)
	}
	if strings.Contains(second.stdin, "At station build.") || strings.Contains(second.stdin, replacesEarlier) {
		t.Errorf("second build's stdin holds the station's prompt:\n%s", second.stdin)
	}
}

func TestRunOnce_AReturnVisitGetsTheStationPromptWhenItsThreadBeganInAFreshExecWithOnlyTheReply(t *testing.T) {
	// Given G-1 at a context: resume codex build station listing ask_person, whose first codex start asks the person
	// without naming a thread, so the reply runs a fresh exec that names one, and whose codex review sends it back once
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	onProvider(f, "build", definition.ProviderCodex)
	onProvider(f, "review", definition.ProviderCodex)
	withAskPerson(f)
	starts := countingCodex(t, codexScripts(t,
		`tool ask_person '{"question":"Which colour?"}'
sed -n '$p' '`+testdataPath(t, "codex/success.jsonl")+`'
exit 0`,
		"finish_ok", finishWith("changes"), "finish_ok", finishWith("pass")))
	parkG1(t, f)
	if err := f.runner.Reply(t.Context(), "G", 1, "build", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build resumes the thread the reply's exec began, with the station's prompt on stdin
	calls := starts()
	if len(calls) != 5 {
		t.Fatalf("codex started %d times, want 5", len(calls))
	}
	second := calls[3]
	if !resumesThread(second.args) {
		t.Errorf("second build's args = %q, want them to end resume %s -", second.args, codexThread)
	}
	for _, want := range []string{replacesEarlier, "At station build."} {
		if !strings.Contains(second.stdin, want) {
			t.Errorf("second build's stdin lacks %q:\n%s", want, second.stdin)
		}
	}
}
