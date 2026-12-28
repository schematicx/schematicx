package engine_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// skippingReviews makes f's factory build → review-altair → review-polaris → end, review-altair skipped on to
// review-polaris when altair approved and entered at most maxVisits times, 0 for no limit, with G-1 at build.
func skippingReviews(t *testing.T, f fixture, maxVisits int) {
	t.Helper()
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	altair.MaxVisits = maxVisits
	withStations(t, f, station("build", to("review-altair")), altair, station("review-polaris", to(factory.End)))
}

// skippedStations are the stations named by the skipped event entries of G-1's run runID, in order.
func skippedStations(t *testing.T, f fixture, runID int64) []string {
	t.Helper()
	entries, err := f.store.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("entries of run %d: %v", runID, err)
	}
	var stations []string
	for _, e := range entries {
		if e.Kind != factory.KindEvent {
			continue
		}
		var data factory.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		if data.Event == factory.EventSkipped {
			stations = append(stations, data.Station)
		}
	}
	return stations
}

func TestFinish_SkipsAStationWhoseSkipConditionsAreMet(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, whose next station review-altair is skipped to review-polaris when altair approved, with
	// altair's approve kept, and agents that finish
	f := newFixture(t, "")
	skippingReviews(t, f, 0)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	starts := scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run, keeping review-altair as its exit, holds a skipped entry naming review-altair, no agent
	// started there, and G-1's next run was at review-polaris
	runs := mainRuns(t, f, 1)
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, runs); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"build", "review-polaris"}, starts()); diff != "" {
		t.Errorf("agents started at (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[1].ID
	if diff := cmp.Diff([]string{"review-altair"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}

func TestFinish_RunsASkippableStationWhenItsConditionsAreNotMet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		reviews []keptReview
	}{
		{"altair approved, then requested changes", []keptReview{
			{"altair", "approve", "aaa"}, {"altair", "request_changes", "bbb"},
		}},
		{"altair never reviewed", []keptReview{{"vega", "approve", "aaa"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose next station review-altair is skipped to review-polaris when altair approved,
			// with the case's reviews kept, and agents that finish
			f := newFixture(t, "")
			skippingReviews(t, f, 0)
			keepReviewsAt(t, f, "build", tt.reviews...)
			scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

			// When the engine runs once
			if err := f.engine.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then G-1 ran at review-altair after build, and the build run holds no skipped entry
			kept := len(tt.reviews)
			want := []visit{
				{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
				{Station: "review-altair", Number: 1, Status: factory.RunDone, Next: "review-polaris"},
				{Station: "review-polaris", Number: 1, Status: factory.RunDone, Next: factory.End},
			}
			if diff := cmp.Diff(want, mainRuns(t, f, kept)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
			if got := skippedStations(t, f, runsOfG1(t, f)[kept].ID); len(got) != 0 {
				t.Errorf("skipped entries of the build run = %v, want none", got)
			}
		})
	}
}

func TestFinish_EntersASkippedStationUpToItsMaxVisitsOnceItsConditionsNoLongerHold(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build finished into review-altair (max_visits 1), skipped while altair's approve stood, whose
	// agent at review-polaris then failed, and altair's later request_changes kept
	f := newFixture(t, "")
	skippingReviews(t, f, 1)
	f.engine.Definition.Current().Factories[0].Stations[2].Next = factory.Next{
		Outcomes: map[string]string{"pass": factory.End, "changes": "build"},
	}
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	scriptedClaude(t, f.engine, "finish_ok", "exit 1", finishWith("changes"), "finish_ok", "finish_ok", finishWith("pass"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runs := runsOfG1(t, f)
	review := factory.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "request_changes", Commit: "bbb", ReviewID: 200,
		URL: "https://github.com/acme/widgets/pull/12", At: now,
	}
	if err := f.store.SaveRunReview(t.Context(), runs[len(runs)-1].ID, review); err != nil {
		t.Fatalf("save review: %v", err)
	}

	// When retrying review-polaris, whose agent sends G-1 back to build, which finishes into review-altair again
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then an agent ran at review-altair as its first visit and G-1 went on to review-polaris and end
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: factory.RunFailed},
		{Station: "review-polaris", Number: 1, Status: factory.RunDone, Outcome: "changes", Next: "build"},
		{Station: "build", Number: 3, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: factory.RunDone, Next: "review-polaris"},
		{Station: "review-polaris", Number: 2, Status: factory.RunDone, Outcome: "pass", Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestSpawn_StartsAnAgentAtASkippableStationWhileItsConditionsHold(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which may spawn at review-altair, skipped to review-polaris when altair approved, with
	// altair's approve kept, a build agent that spawns at review-altair and finishes, and a spawned agent that finishes
	f := newFixture(t, "")
	skippingReviews(t, f, 0)
	f.engine.Definition.Current().Factories[0].Stations[0].Spawns = []string{"review-altair"}
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	spawningClaude(t, f.engine,
		`if [ -n "$resume" ]; then finish_ok; else tool spawn '{"station":"review-altair","title":"Review",`+
			`"message":"Review it."}'; tool wait '{}'; fi`,
		"finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then a run spawned by build ran at review-altair and ended done
	var spawned []visit
	for _, r := range runsOfG1(t, f) {
		if r.SpawnedBy != nil {
			spawned = append(spawned, visit{Station: r.Station, Number: r.Number, Status: r.Status})
		}
	}
	want := []visit{{Station: "review-altair", Number: 1, Status: factory.RunDone}}
	if diff := cmp.Diff(want, spawned); diff != "" {
		t.Errorf("spawned runs (-want +got):\n%s", diff)
	}
}

// twoReviewers makes f's factory build → review-altair → review-polaris → merge → end, review-altair skipped on to
// review-polaris when altair approved, review-polaris skipped on to merge when polaris approved, and merge a wait
// station for pr_merged, with G-1 at build.
func twoReviewers(t *testing.T, f fixture) {
	t.Helper()
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	polaris := station("review-polaris", to("merge"))
	polaris.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"polaris"}}, To: "merge"}
	merge := station("merge", to(factory.End))
	merge.WaitsFor = factory.WaitPRMerged
	withStations(t, f, station("build", to("review-altair")), altair, polaris, merge)
	f.engine.Definition.Current().Factories[0].Stations[3].Prompt = ""
}

func TestFinish_FollowsSkipsThroughBothReviewStationsToMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 at build of build → review-altair → review-polaris → merge, each review skipped when its reviewer
	// approved, with altair's and polaris's approves kept, and an agent that finishes
	f := newFixture(t, "")
	twoReviewers(t, f)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"}, keptReview{"polaris", "approve", "aaa"})
	starts := scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 waits at merge, only the build run ran, and it holds skipped entries for review-altair then
	// review-polaris
	if d := detail(t, f.store); d.Item.Station != "merge" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want merge waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
	want := []visit{{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"}}
	if diff := cmp.Diff(want, mainRuns(t, f, 2)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"build"}, starts()); diff != "" {
		t.Errorf("agents started at (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[2].ID
	if diff := cmp.Diff([]string{"review-altair", "review-polaris"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}

func TestFinish_StopsTheSkipChainAtTheFirstStationWhoseConditionsAreNotMet(t *testing.T) {
	t.Parallel()

	// Given G-1 at build of build → review-altair → review-polaris → merge, each review skipped when its reviewer
	// approved, with only altair's approve kept, and agents that finish
	f := newFixture(t, "")
	twoReviewers(t, f)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	starts := scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run skipped only review-altair, and G-1's next run was queued and run at review-polaris
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: factory.RunDone, Next: "merge"},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"build", "review-polaris"}, starts()); diff != "" {
		t.Errorf("agents started at (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[1].ID
	if diff := cmp.Diff([]string{"review-altair"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}

func TestFinish_EndsASkipChainThatLeadsInACircleAtAStationOfTheChain(t *testing.T) {
	t.Parallel()

	// Given G-1 at build of build → review-altair ⇄ review-polaris, each review skipped to the other when altair
	// approved, a circle the definition check would refuse, with altair's approve kept, and agents that finish
	f := newFixture(t, "")
	when := &factory.Requires{Approved: []string{"altair"}}
	altair := station("review-altair", to(factory.End))
	altair.Skip = &factory.Skip{When: when, To: "review-polaris"}
	polaris := station("review-polaris", to(factory.End))
	polaris.Skip = &factory.Skip{When: when, To: "review-altair"}
	withStations(t, f, station("build", to("review-altair")), altair, polaris)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run skipped each review once and G-1's next run was at review-altair, where the chain began
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[1].ID
	if diff := cmp.Diff([]string{"review-altair", "review-polaris"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}

func TestFinish_SkipsAStationThatHasReachedItsMaxVisitsWhenItsConditionsAreMet(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build finished into review-altair (max_visits 1), which ran once, whose agent at review-polaris
	// then failed, and altair's approve kept since
	f := newFixture(t, "")
	skippingReviews(t, f, 1)
	f.engine.Definition.Current().Factories[0].Stations[2].Next = factory.Next{
		Outcomes: map[string]string{"pass": factory.End, "changes": "build"},
	}
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "exit 1", finishWith("changes"), "finish_ok", finishWith("pass"))
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runs := runsOfG1(t, f)
	review := factory.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "approve", Commit: "aaa", ReviewID: 200,
		URL: "https://github.com/acme/widgets/pull/12", At: now,
	}
	if err := f.store.SaveRunReview(t.Context(), runs[1].ID, review); err != nil {
		t.Fatalf("save review: %v", err)
	}

	// When retrying review-polaris, whose agent sends G-1 back to build, which finishes into review-altair again
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then build's second finish passed review-altair by, on to review-polaris, rather than failing at its limit
	want := []visit{
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: factory.RunDone, Next: "review-polaris"},
		{Station: "review-polaris", Number: 1, Status: factory.RunFailed},
		{Station: "review-polaris", Number: 1, Status: factory.RunDone, Outcome: "changes", Next: "build"},
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-polaris", Number: 2, Status: factory.RunDone, Outcome: "pass", Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 0)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RunsASkippableStationWhoseSkipLeadsToAStationThatHasReachedItsMaxVisits(t *testing.T) {
	t.Parallel()

	// Given G-1 whose build went through review-altair to review-polaris (max_visits 1), which sent it back to build,
	// whose agent then failed, and altair's approve kept since
	f := newFixture(t, "")
	skippingReviews(t, f, 0)
	polaris := &f.engine.Definition.Current().Factories[0].Stations[2]
	polaris.MaxVisits = 1
	polaris.Next = factory.Next{Outcomes: map[string]string{"pass": factory.End, "changes": "build"}}
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", finishWith("changes"), "exit 1", "finish_ok", "finish_ok")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runs := runsOfG1(t, f)
	review := factory.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "approve", Commit: "aaa", ReviewID: 200,
		URL: "https://github.com/acme/widgets/pull/12", At: now,
	}
	if err := f.store.SaveRunReview(t.Context(), runs[1].ID, review); err != nil {
		t.Fatalf("save review: %v", err)
	}

	// When retrying build, which finishes into review-altair again
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then an agent ran at review-altair after the retried build, which holds no skipped entry
	got := mainRuns(t, f, 0)
	if len(got) < 6 || got[4].Station != "build" || got[5].Station != "review-altair" {
		t.Fatalf("runs = %+v, want the retried build followed by a run at review-altair", got)
	}
	if skipped := skippedStations(t, f, runsOfG1(t, f)[4].ID); len(skipped) != 0 {
		t.Errorf("skipped entries of the retried build run = %v, want none", skipped)
	}
}

// skippedCheck makes f's factory review → check → ship, check skipped on to ship when review passed, and ship ending
// G-1 with done or sending it back to review with back, with PR #12 at head aaa.
func skippedCheck(t *testing.T, f fixture) {
	t.Helper()
	check := station("check", to("ship"))
	check.Skip = &factory.Skip{When: &factory.Requires{Passed: []string{"review"}}, To: "ship"}
	ship := station("ship", factory.Next{Outcomes: map[string]string{"done": factory.End, "back": "review"}})
	passingStations(t, f, "aaa")
	withStations(t, f, check, reviewStation("check", "check"), ship)
}

func TestFinish_CountsTheFinishingReviewTowardASkipThatRequiresItsPass(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, which has not reviewed before, whose exits lead to check, skipped on to ship when review
	// passed, and a review agent that passes
	f := newFixture(t, "")
	skippedCheck(t, f)
	setStation(t, f, "review")
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+passArgs+"'", finishWith("done"))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then review's pass passed check by, on to ship
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "pass", Next: "check"},
		{Station: "ship", Number: 1, Status: factory.RunDone, Outcome: "done", Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 0)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RunsAStationWhoseSkipRequiresAPassWhenTheFinishingReviewFindsChanges(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, whose exits lead to check, skipped on to ship when review passed, a review agent that
	// passes, an agent at ship that sends G-1 back to review, a review agent that then finds changes, and agents that
	// finish
	f := newFixture(t, "")
	skippedCheck(t, f)
	setStation(t, f, "review")
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+passArgs+"'", finishWith("back"), finishWith("changes"),
		"finish_ok", finishWith("done"))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the changes found, not the earlier pass, are review's latest review, so an agent ran at check
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "pass", Next: "check"},
		{Station: "ship", Number: 1, Status: factory.RunDone, Outcome: "back", Next: "review"},
		{Station: "review", Number: 2, Status: factory.RunDone, Outcome: "changes", Next: "check"},
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "ship"},
		{Station: "ship", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 0)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_FollowsTheSkipOfAStationThatHasReachedItsMaxVisits(t *testing.T) {
	t.Parallel()

	// Given G-1 at build of build → review-altair → review-polaris (max_visits 1, run twice) → ship, each review
	// skipped when its reviewer approved, with both approves kept, and agents that finish
	f := newFixture(t, "")
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	polaris := station("review-polaris", to("ship"))
	polaris.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"polaris"}}, To: "ship"}
	polaris.MaxVisits = 1
	withStations(t, f, station("build", to("review-altair")), altair, polaris, station("ship", to(factory.End)))
	setStation(t, f, "review-polaris")
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"}, keptReview{"polaris", "approve", "aaa"})
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then build's finish passed both reviews by, on to ship
	want := []visit{
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "review-altair"},
		{Station: "ship", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 2)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[2].ID
	if diff := cmp.Diff([]string{"review-altair", "review-polaris"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAnOutcomeIntoAFullStationWhileAnotherOutcomeToItIsSkippedPast(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, whose pass and changes both lead to check (max_visits 1), skipped on to ship when review
	// passed; a review that finds changes, check, and ship sending G-1 back; then a review that tries changes, which
	// would enter check a second time, and passes after the refusal
	f := newFixture(t, "")
	skippedCheck(t, f)
	f.engine.Definition.Current().Factories[0].Stations[0].MaxVisits = 1
	setStation(t, f, "review")
	scriptedClaude(t, f.engine, finishWith("changes"), "finish_ok", finishWith("back"),
		finishWith("changes")+"\ntool read_pr '{}'\nfinish '"+passArgs+"'", finishWith("done"))

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second review's changes were refused rather than failing the run, and its pass went past check to ship
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "changes", Next: "check"},
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "ship"},
		{Station: "ship", Number: 1, Status: factory.RunDone, Outcome: "back", Next: "review"},
		{Station: "review", Number: 2, Status: factory.RunDone, Outcome: "pass", Next: "check"},
		{Station: "ship", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 0)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_HoldsAtAWaitingStationWhoseOnlyExitIsFullButSkippedPast(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, which waits for pr_merged and leads to review-altair (max_visits 1, run once), skipped on
	// to review-polaris when altair approved, with altair's approve kept, PR #12 open, and an agent that finishes
	f := newFixture(t, "")
	review := station("review", to("review-altair"))
	review.WaitsFor = factory.WaitPRMerged
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	altair.MaxVisits = 1
	withStations(t, f, review, altair, station("review-polaris", to(factory.End)))
	setStation(t, f, "review-altair")
	keepReviewsAt(t, f, "review", keptReview{"altair", "approve", "aaa"})
	setPR(t, f, 12)
	gh := &prGitHub{}
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	scriptedClaude(t, f.engine, "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review run ended done and G-1 is held at review, waiting for its PR to merge
	want := []visit{{Station: "review", Number: 1, Status: factory.RunDone, Next: "review-altair"}}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "review" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_StopsAtTheSkippedStationWhenItsSkipLeadsBackToTheFinishingStationAtItsMaxVisits(t *testing.T) {
	t.Parallel()

	// Given G-1 at its first visit of build (max_visits 1), whose next station review-altair is skipped back to
	// build when altair approved, with altair's approve kept, and agents that finish
	f := newFixture(t, "")
	build := station("build", to("review-altair"))
	build.MaxVisits = 1
	altair := station("review-altair", to(factory.End))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "build"}
	withStations(t, f, build, altair, station("ship", to(factory.End)))
	setStation(t, f, "ship")
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	scriptedClaude(t, f.engine, "finish_ok", "finish_ok")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then build's visit counted toward its limit, so G-1 ran at review-altair and the build run holds no skipped entry
	want := []visit{
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if got := skippedStations(t, f, runsOfG1(t, f)[1].ID); len(got) != 0 {
		t.Errorf("skipped entries of the build run = %v, want none", got)
	}
}
