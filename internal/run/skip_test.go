package run_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// skippingReviews makes f's factory build → review-altair → review-polaris → end, review-altair skipped on to
// review-polaris when altair approved and entered at most maxVisits times, 0 for no limit, with G-1 at build.
func skippingReviews(t *testing.T, f fixture, maxVisits int) {
	t.Helper()
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &definition.Skip{When: &definition.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	altair.MaxVisits = maxVisits
	withStations(t, f, station("build", to("review-altair")), altair, station("review-polaris", to(run.End)))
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
		if e.Kind != run.KindEvent {
			continue
		}
		var data run.EventData
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatalf("event entry %s: %v", e.Data, err)
		}
		if data.Event == run.EventSkipped {
			stations = append(stations, data.Station)
		}
	}
	return stations
}

func TestFinish_SkipsAStationWhoseSkipConditionsAreMet(t *testing.T) {
	// Given G-1 at build, whose next station review-altair is skipped to review-polaris when altair approved, with
	// altair's approve kept, and agents that finish
	f := newFixture(t, "")
	skippingReviews(t, f, 0)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	starts := scriptedClaude(t, "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run, keeping review-altair as its exit, holds a skipped entry naming review-altair, no agent
	// started there, and G-1's next run was at review-polaris
	runs := mainRuns(t, f, 1)
	want := []visit{
		{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: run.Done, Next: run.End},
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
			scriptedClaude(t, "finish_ok", "finish_ok", "finish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then G-1 ran at review-altair after build, and the build run holds no skipped entry
			kept := len(tt.reviews)
			want := []visit{
				{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"},
				{Station: "review-altair", Number: 1, Status: run.Done, Next: "review-polaris"},
				{Station: "review-polaris", Number: 1, Status: run.Done, Next: run.End},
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
	// Given G-1 whose build finished into review-altair (max_visits 1), skipped while altair's approve stood, whose
	// agent at review-polaris then failed, and altair's later request_changes kept
	f := newFixture(t, "")
	skippingReviews(t, f, 1)
	f.runner.Definition.Current().Factories[0].Stations[2].Next = definition.Next{
		Outcomes: map[string]string{"pass": run.End, "changes": "build"},
	}
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	scriptedClaude(t, "finish_ok", "exit 1", finishWith("changes"), "finish_ok", "finish_ok", finishWith("pass"))
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runs := runsOfG1(t, f)
	review := run.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "request_changes", Commit: "bbb", ReviewID: 200,
		URL: "https://github.com/acme/widgets/pull/12", At: now,
	}
	if err := f.store.SaveRunReview(t.Context(), runs[len(runs)-1].ID, review); err != nil {
		t.Fatalf("save review: %v", err)
	}

	// When retrying review-polaris, whose agent sends G-1 back to build, which finishes into review-altair again
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then an agent ran at review-altair as its first visit and G-1 went on to review-polaris and end
	want := []visit{
		{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: run.Failed},
		{Station: "review-polaris", Number: 1, Status: run.Done, Outcome: "changes", Next: "build"},
		{Station: "build", Number: 3, Status: run.Done, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: run.Done, Next: "review-polaris"},
		{Station: "review-polaris", Number: 2, Status: run.Done, Outcome: "pass", Next: run.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestSpawn_StartsAnAgentAtASkippableStationWhileItsConditionsHold(t *testing.T) {
	// Given G-1 at build, which may spawn at review-altair, skipped to review-polaris when altair approved, with
	// altair's approve kept, a build agent that spawns at review-altair and finishes, and a spawned agent that finishes
	f := newFixture(t, "")
	skippingReviews(t, f, 0)
	f.runner.Definition.Current().Factories[0].Stations[0].Spawns = []string{"review-altair"}
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	spawningClaude(t,
		`if [ -n "$resume" ]; then finish_ok; else tool spawn '{"station":"review-altair","title":"Review",`+
			`"message":"Review it."}'; tool wait '{}'; fi`,
		"finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then a run spawned by build ran at review-altair and ended done
	var spawned []visit
	for _, r := range runsOfG1(t, f) {
		if r.SpawnedBy != nil {
			spawned = append(spawned, visit{Station: r.Station, Number: r.Number, Status: r.Status})
		}
	}
	want := []visit{{Station: "review-altair", Number: 1, Status: run.Done}}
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
	altair.Skip = &definition.Skip{When: &definition.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	polaris := station("review-polaris", to("merge"))
	polaris.Skip = &definition.Skip{When: &definition.Requires{Approved: []string{"polaris"}}, To: "merge"}
	merge := station("merge", to(run.End))
	merge.WaitsFor = run.WaitPRMerged
	withStations(t, f, station("build", to("review-altair")), altair, polaris, merge)
	f.runner.Definition.Current().Factories[0].Stations[3].Prompt = ""
}

func TestFinish_FollowsSkipsThroughBothReviewStationsToMerge(t *testing.T) {
	// Given G-1 at build of build → review-altair → review-polaris → merge, each review skipped when its reviewer
	// approved, with altair's and polaris's approves kept, and an agent that finishes
	f := newFixture(t, "")
	twoReviewers(t, f)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"}, keptReview{"polaris", "approve", "aaa"})
	starts := scriptedClaude(t, "finish_ok", "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 waits at merge, only the build run ran, and it holds skipped entries for review-altair then
	// review-polaris
	if d := detail(t, f.store); d.Item.Station != "merge" || d.WaitFor != run.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want merge waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
	want := []visit{{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"}}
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
	// Given G-1 at build of build → review-altair → review-polaris → merge, each review skipped when its reviewer
	// approved, with only altair's approve kept, and agents that finish
	f := newFixture(t, "")
	twoReviewers(t, f)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	starts := scriptedClaude(t, "finish_ok", "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run skipped only review-altair, and G-1's next run was queued and run at review-polaris
	want := []visit{
		{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"},
		{Station: "review-polaris", Number: 1, Status: run.Done, Next: "merge"},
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
	// Given G-1 at build of build → review-altair ⇄ review-polaris, each review skipped to the other when altair
	// approved, a circle the definition check would refuse, with altair's approve kept, and agents that finish
	f := newFixture(t, "")
	when := &definition.Requires{Approved: []string{"altair"}}
	altair := station("review-altair", to(run.End))
	altair.Skip = &definition.Skip{When: when, To: "review-polaris"}
	polaris := station("review-polaris", to(run.End))
	polaris.Skip = &definition.Skip{When: when, To: "review-altair"}
	withStations(t, f, station("build", to("review-altair")), altair, polaris)
	keepReviewsAt(t, f, "build", keptReview{"altair", "approve", "aaa"})
	scriptedClaude(t, "finish_ok", "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the build run skipped each review once and G-1's next run was at review-altair, where the chain began
	want := []visit{
		{Station: "build", Number: 2, Status: run.Done, Next: "review-altair"},
		{Station: "review-altair", Number: 1, Status: run.Done, Next: run.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	buildRun := runsOfG1(t, f)[1].ID
	if diff := cmp.Diff([]string{"review-altair", "review-polaris"}, skippedStations(t, f, buildRun)); diff != "" {
		t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
	}
}
