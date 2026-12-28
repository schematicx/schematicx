package engine_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

// waitStationFixture is G-1 at build of a factory build → merge → deploy → end, where merge is a wait station for
// pr_merged; G-1 has PR #12 when withPR is set. The engine reads the fake GitHub gh, logs into the returned buffer and
// starts a claude that finishes at each station, whose starts the returned func reads.
func waitStationFixture(t *testing.T, gh *prGitHub, withPR bool) (fixture, *bytes.Buffer, func() []string) {
	t.Helper()
	f := newFixture(t, "")
	merge := station("merge", to("deploy"))
	merge.WaitsFor = factory.WaitPRMerged
	withStations(t, f, station("build", to("merge")), merge, station("deploy", to(factory.End)))
	f.engine.Definition.Current().Factories[0].Stations[1].Prompt = ""
	if withPR {
		setPR(t, f, 12)
	}
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	return f, &logs, scriptedClaude(t, f.engine, "finish_ok", "finish_ok")
}

func runOnce(t *testing.T, r *engine.Engine) {
	t.Helper()
	if err := r.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

// assertAtWaitStation fails unless G-1 is at merge waiting for pr_merged, with only build's run, done.
func assertAtWaitStation(t *testing.T, f fixture) {
	t.Helper()
	want := []visit{{Station: "build", Number: 1, Status: factory.RunDone, Next: "merge"}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "merge" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want merge waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestRunOnce_MovesIntoAWaitStationWithoutStartingClaudeThere(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 at build, which leads to the wait station merge, a labeler and a subscriber
	f, _, started := waitStationFixture(t, &prGitHub{}, true)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the engine runs once
	runOnce(t, f.engine)

	// Then claude started once, at build; G-1 waits at merge with no run there, its label moved from build to merge,
	// and the move to merge with no agent was published, then the waiting status at a higher seq
	if diff := cmp.Diff([]string{"build"}, started()); diff != "" {
		t.Errorf("stations of claude's starts (-want +got):\n%s", diff)
	}
	assertAtWaitStation(t, f)
	want := []string{"add factory:merge to acme/widgets#7", "remove factory:build from acme/widgets#7"}
	if diff := cmp.Diff(want, labels.recorded()); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
	var published []engine.Event
	for len(events) > 0 {
		published = append(published, <-events)
	}
	if len(published) < 2 {
		t.Fatalf("events = %+v, want them to end with the move and waiting", published)
	}
	moved, waiting := published[len(published)-2], published[len(published)-1]
	if diff := cmp.Diff(&factory.Move{Station: "merge"}, moved.Moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	if waiting.Moved != nil || waiting.Entry != nil || waiting.Status != factory.RunWaiting || waiting.Seq <= moved.Seq {
		t.Errorf("last event %+v after the move at seq %d, want the waiting status at a higher seq", waiting, moved.Seq)
	}
}

func TestCheckWaits_MovesFromAWaitStationToItsNextOnlyOnThePassAfterThePRMerges(t *testing.T) {
	t.Parallel()

	// Given G-1 at the wait station merge after build finished, a pass that saw PR #12 open, then PR #12 merged, a
	// labeler and a subscriber
	gh := &prGitHub{}
	f, _, started := waitStationFixture(t, gh, true)
	runOnce(t, f.engine)
	checkWaits(t, f.engine)
	assertAtWaitStation(t, f)
	gh.set("closed", true, 0)
	labels := &fakeLabeler{}
	labelWith(t, f, labels, nil)
	f.engine.Events = &engine.Events{}
	events, unsubscribe := f.engine.Events.Subscribe("G-1")
	defer unsubscribe()

	// When the waits are checked, then the engine runs once
	checkWaits(t, f.engine)
	labelledOnSettle := labels.recorded()
	runOnce(t, f.engine)

	// Then the merged event entry is published, then the move to deploy's agent 1; the event is build's run's last entry
	// before its end, the settling moved G-1's label from merge to deploy, and claude started at build and deploy, never at merge
	entry := <-events
	if entry.Entry == nil || entry.Entry.Kind != factory.KindEvent {
		t.Fatalf("first event = %+v, want the event entry", entry)
	}
	moved := <-events
	if diff := cmp.Diff(&factory.Move{Station: "deploy", Number: 1}, moved.Moved); diff != "" || moved.Seq <= entry.Seq {
		t.Errorf("second event at seq %d after %d; move (-want +got):\n%s", moved.Seq, entry.Seq, diff)
	}
	build, err := f.store.AgentRun(t.Context(), "g", 1, "build", 1)
	if err != nil {
		t.Fatal(err)
	}
	if last := build.Entries[len(build.Entries)-1]; last.Kind != factory.KindEvent {
		t.Errorf("build's last entry is %s, want the event", last.Kind)
	}
	want := []string{"add factory:deploy to acme/widgets#7", "remove factory:merge from acme/widgets#7"}
	if diff := cmp.Diff(want, labelledOnSettle); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"build", "deploy"}, started()); diff != "" {
		t.Errorf("stations of claude's starts (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "deploy" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want deploy, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_KeepsAWorkItemWithoutAPRWaitingAtAWaitStationAndLogsEachPass(t *testing.T) {
	t.Parallel()

	// Given G-1 without a PR at the wait station merge after build finished
	f, logs, _ := waitStationFixture(t, &prGitHub{}, false)
	runOnce(t, f.engine)

	// When the waits are checked three times
	for range 3 {
		checkWaits(t, f.engine)
	}

	// Then G-1 still waits at merge, and each pass logged that it has no PR, naming the work item
	assertAtWaitStation(t, f)
	if n := strings.Count(logs.String(), "has no PR"); n != 3 {
		t.Errorf("log has %d lines on the missing PR, want 3:\n%s", n, logs)
	}
	if !strings.Contains(logs.String(), "work_item=G-1") {
		t.Errorf("log %q does not name work item G-1", logs)
	}
}

func TestRunOnce_FailsAQueuedRunAtAWaitStationWithoutStartingClaude(t *testing.T) {
	t.Parallel()

	// Given G-1 with a queued run at merge, a wait station, as no move ever makes
	f, _, started := waitStationFixture(t, &prGitHub{}, true)
	setStation(t, f, "merge")

	// When the engine runs once
	runOnce(t, f.engine)

	// Then claude never started and the run failed, saying merge is a wait station
	if got := started(); len(got) != 0 {
		t.Errorf("claude started at %v, want never", got)
	}
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != factory.RunFailed || !strings.Contains(d.Run.FailureReason, "wait station") {
		t.Errorf("latest run %+v, want failed as merge is a wait station", d.Run)
	}
}

// waitIntoSkippingReview is G-1 held at the wait station merged, waiting for pr_merged on PR #12, after build finished
// into it, in a factory build → merged → review-altair → review-polaris → end, review-altair skipped on to
// review-polaris when altair approved, with reviews kept; the returned func sets PR #12 merged.
func waitIntoSkippingReview(t *testing.T, reviews ...keptReview) (fixture, func()) {
	t.Helper()
	f := newFixture(t, "")
	merged := station("merged", to("review-altair"))
	merged.WaitsFor = factory.WaitPRMerged
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	withStations(t, f, station("build", to("merged")), merged, altair, station("review-polaris", to(factory.End)))
	f.engine.Definition.Current().Factories[0].Stations[1].Prompt = ""
	keepReviewsAt(t, f, "build", reviews...)
	setPR(t, f, 12)
	gh := &prGitHub{}
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	scriptedClaude(t, f.engine, "finish_ok")
	runOnce(t, f.engine)
	return f, func() { gh.set("closed", true, 0) }
}

// eventsOf are the events of the run runID's event entries, each with the station it names, in order.
func eventsOf(t *testing.T, f fixture, runID int64) []string {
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
		events = append(events, strings.TrimSpace(data.Event+" "+data.Station))
	}
	return events
}

func TestCheckWaits_SkipsTheStationASettledWaitSendsTheWorkItemToWhenItsSkipConditionsAreMet(t *testing.T) {
	t.Parallel()

	// Given G-1 held at merged, whose exit review-altair is skipped to review-polaris when altair approved, with
	// altair's approve kept, and PR #12 merged
	f, merge := waitIntoSkippingReview(t, keptReview{"altair", "approve", "aaa"})
	merge()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 is at review-polaris with a run queued there and none at review-altair, and the held build run holds
	// the merged event entry followed by a skipped entry naming review-altair
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "merged"},
		{Station: "review-polaris", Number: 1, Status: factory.RunQueued},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "review-polaris" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want review-polaris, not waiting", d.Item.Station, d.WaitFor)
	}
	held := runsOfG1(t, f)[1].ID
	if diff := cmp.Diff([]string{factory.EventMerged, "skipped review-altair"}, eventsOf(t, f, held)); diff != "" {
		t.Errorf("event entries of the held run (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_EntersTheSkippableStationASettledWaitSendsTheWorkItemToWhenItsSkipConditionsAreNotMet(
	t *testing.T,
) {
	// Given G-1 held at merged, whose exit review-altair is skipped to review-polaris when altair approved, with only
	// vega's approve kept, and PR #12 merged
	f, merge := waitIntoSkippingReview(t, keptReview{"vega", "approve", "aaa"})
	merge()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1 is at review-altair with a run queued there, and the held build run holds no skipped entry
	want := []visit{
		{Station: "build", Number: 2, Status: factory.RunDone, Next: "merged"},
		{Station: "review-altair", Number: 1, Status: factory.RunQueued},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "review-altair" {
		t.Errorf("G-1 at %q, want review-altair", d.Item.Station)
	}
	if diff := cmp.Diff([]string{factory.EventMerged}, eventsOf(t, f, runsOfG1(t, f)[1].ID)); diff != "" {
		t.Errorf("event entries of the held run (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsWaitingWhileTheWayIsFullAndSettlesOnceASkipOpensIt(t *testing.T) {
	t.Parallel()

	// Given G-1 held at the wait station merged, whose exit review-altair (max_visits 1) ran once and is skipped on
	// to review-polaris when altair approved, with altair's latest review a request_changes, and PR #12 merged
	f := newFixture(t, "")
	merged := station("merged", to("review-altair"))
	merged.WaitsFor = factory.WaitPRMerged
	altair := station("review-altair", to("review-polaris"))
	altair.Skip = &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review-polaris"}
	altair.MaxVisits = 1
	withStations(t, f, station("build", to("merged")), merged, altair, station("review-polaris", to(factory.End)))
	f.engine.Definition.Current().Factories[0].Stations[1].Prompt = ""
	setStation(t, f, "review-altair")
	keepReviewsAt(t, f, "build", keptReview{"altair", "request_changes", "aaa"})
	setPR(t, f, 12)
	gh := &prGitHub{}
	gh.set("open", false, 0)
	f.engine.Pulls = githubClient(t, gh)
	scriptedClaude(t, f.engine, "finish_ok")
	runOnce(t, f.engine)
	gh.set("closed", true, 0)

	// When the waits are checked, altair then approves, and the waits are checked again
	checkWaits(t, f.engine)
	kept := detail(t, f.store)
	held := runsOfG1(t, f)[1].ID
	review := factory.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "approve", Commit: "bbb", ReviewID: 300,
		URL: "https://github.com/acme/widgets/pull/12", At: now,
	}
	if err := f.store.SaveRunReview(t.Context(), held, review); err != nil {
		t.Fatalf("save review: %v", err)
	}
	checkWaits(t, f.engine)

	// Then G-1 was still held at merged after the first check, and after the second it is at review-polaris with a run
	// queued there and none at review-altair
	if kept.Item.Station != "merged" || kept.WaitFor != factory.WaitPRMerged {
		t.Errorf("after the first check G-1 at %q waiting for %q, want merged waiting for pr_merged",
			kept.Item.Station, kept.WaitFor)
	}
	want := []visit{
		{Station: "build", Number: 1, Status: factory.RunDone, Next: "merged"},
		{Station: "review-polaris", Number: 1, Status: factory.RunQueued},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}
