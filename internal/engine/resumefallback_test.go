package engine_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// refusesResume is a fake claude start that, given --resume, exits 1 as claude does for a session it no longer has,
// and otherwise runs then.
func refusesResume(then string) string {
	return `if [ -n "$resume" ]; then
  echo "No conversation found with session ID: $resume" >&2
  exit 1
fi
` + then
}

// runEvents are the events of the event entries of run runID.
func runEvents(t *testing.T, f fixture, runID int64) []string {
	t.Helper()
	entries, err := f.store.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("entries of run %d: %v", runID, err)
	}
	var events []string
	for _, e := range entries {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		events = append(events, data.Event)
	}
	return events
}

// secondBuildRun is G-1's second run at build.
func secondBuildRun(t *testing.T, f fixture) factory.Run {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("runs of G-1: %v", err)
	}
	for _, r := range runs {
		if r.Station == "build" && r.Number == 2 {
			return r
		}
	}
	t.Fatalf("G-1 has no second build run in %+v", runs)
	return factory.Run{}
}

func TestRunOnce_AReturnVisitWhoseSessionIsGoneStartsAFreshSessionWithTheFullPrompt(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, and a claude that refuses to
	// resume the second build's stored session but finishes in a fresh one
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.runner, "finish_ok", finishWith("changes"), refusesResume("finish_ok"), refusesResume("finish_ok"),
		finishWith("pass"))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build ends done after a second claude call without --resume and with the full prompt, and its
	// history holds the fallback event
	got := starts()
	if len(got) != 5 {
		t.Fatalf("claude started %d times, want 5", len(got))
	}
	if got[2].resume != recordedSession {
		t.Errorf("second build's first --resume = %q, want %q", got[2].resume, recordedSession)
	}
	fallback := got[3]
	if fallback.resume != "" {
		t.Errorf("fallback's --resume = %q, want none", fallback.resume)
	}
	for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
		if !strings.Contains(fallback.prompt, want) {
			t.Errorf("fallback's prompt lacks %q:\n%s", want, fallback.prompt)
		}
	}
	build := secondBuildRun(t, f)
	if build.Status != factory.RunDone {
		t.Errorf("second build = %s (%q), want done", build.Status, build.FailureReason)
	}
	if events := runEvents(t, f, build.ID); !slices.Contains(events, factory.EventSessionNotResumed) {
		t.Errorf("second build's events = %v, want one %s", events, factory.EventSessionNotResumed)
	}
}

func TestRunOnce_FailsAReturnVisitWhoseFreshFallbackAlsoFailsWithoutAThirdCall(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, and a claude that refuses to
	// resume the second build's session and then fails the fresh one
	f := newFixture(t, "")
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.runner, "finish_ok", finishWith("changes"), refusesResume("finish_ok"),
		"echo 'Out of credit' >&2\nexit 1", "finish_ok")

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build failed with the fresh turn's reason after two calls of claude
	if got := starts(); len(got) != 4 {
		t.Fatalf("claude started %d times, want 4", len(got))
	}
	build := secondBuildRun(t, f)
	if build.Status != factory.RunFailed || build.FailureReason != "Out of credit" {
		t.Errorf("second build = %s (%q), want failed with Out of credit", build.Status, build.FailureReason)
	}
}

func TestReply_FailsAsBeforeWhenClaudeRefusesTheParkedSession(t *testing.T) {
	t.Parallel()

	// Given G-1's agent asked the person and waits, and a claude that refuses to resume its session
	f := newFixture(t, "")
	withAskPerson(f)
	calls := filepath.Join(t.TempDir(), "calls")
	stream := testdataPath(t, "success.jsonl")
	fakeClaudeScript(t, f.runner, "echo call >> '"+calls+"'\n"+refusesResume(`sed -n 1p '`+stream+`'
tool ask_person '{"question":"Which colour?"}'
sed -n 3p '`+stream+`'`))
	parkG1(t, f)

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.runner)

	// Then the run failed with claude's error and claude was not started fresh
	if d := detail(t, f.store); d.Run.Status != factory.RunFailed ||
		!strings.HasPrefix(d.Run.FailureReason, "No conversation found with session ID:") {
		t.Errorf("G-1 run = %s (%q), want failed with claude's error", d.Run.Status, d.Run.FailureReason)
	}
	if got := strings.Count(readFile(t, calls), "call"); got != 2 {
		t.Errorf("claude started %d times, want 2", got)
	}
}

// reloadingStore is a run store that calls reload once an EarlierSession lookup finds a session, as a definition reload
// landing between that lookup and the run's start would.
type reloadingStore struct {
	*sqlite.Store
	reload func()
}

func (s reloadingStore) EarlierSession(ctx context.Context, letter string, number int, station, provider string) (
	factory.EarlierSession, bool, error,
) {
	earlier, ok, err := s.Store.EarlierSession(ctx, letter, number, station, provider)
	if ok && err == nil {
		s.reload()
	}
	return earlier, ok, err
}

// withBuildContext is def with a new factory and station list whose first station has context value, leaving def's own
// lists as they are, as a reload publishes a new definition and never changes the one it replaces.
func withBuildContext(def factory.Definition, value string) factory.Definition {
	fac := def.Factories[0]
	fac.Stations = slices.Clone(fac.Stations)
	fac.Stations[0].Context = value
	def.Factories = append([]factory.Factory{fac}, def.Factories[1:]...)
	return def
}

func TestRunOnce_AReturnVisitWhoseStationIsReloadedToFreshStartsAFreshSessionWithTheFullPrompt(t *testing.T) {
	t.Parallel()

	// Given G-1 at a context: resume build station whose review sends it back once, and a reload that makes build
	// context: fresh just after the return visit found its earlier session
	var f fixture
	f = newFixtureWithStore(t, "", "The save button has no label.", func(s *sqlite.Store) engine.Store {
		return reloadingStore{Store: s, reload: func() {
			f.runner.Definition = definition.Fixed(withBuildContext(*f.runner.Definition.Current(), "fresh"))
		}}
	})
	buildAndReview(t, f, "resume")
	starts := recordedClaude(t, f.runner, "finish_ok", finishWith("changes"), "finish_ok", finishWith("pass"))

	// When the runner runs once
	runOnce(t, f.runner)

	// Then the second build starts claude without --resume and with the full prompt
	got := starts()
	if len(got) != 4 {
		t.Fatalf("claude started %d times, want 4", len(got))
	}
	if got[2].resume != "" {
		t.Errorf("second build's --resume = %q, want none", got[2].resume)
	}
	for _, want := range []string{"At station build.", "# Label the button", "<handoff>", "## How to finish"} {
		if !strings.Contains(got[2].prompt, want) {
			t.Errorf("second build's prompt lacks %q:\n%s", want, got[2].prompt)
		}
	}
}
