package run_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// keptReview is a review an earlier run of G-1 posted as identity on commit, verdict being review_pr's.
type keptReview struct {
	identity, verdict, commit string
}

// keepReviews stores each review as posted by its own earlier run of G-1 at station, oldest first and each a minute
// after the one before, and leaves G-1 queued at station.
func keepReviews(t *testing.T, f fixture, station string, reviews ...keptReview) {
	t.Helper()
	for i, r := range reviews {
		at := now.Add(time.Duration(i-len(reviews)) * time.Minute)
		start, err := run.NewEntry(run.KindIssue, run.IssueData{Title: "Label the button"}, at)
		if err != nil {
			t.Fatal(err)
		}
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
		if err != nil {
			t.Fatalf("start run %d: %v", i, err)
		}
		review := run.PostedReview{
			Identity: r.identity, Login: r.identity + "-bot", Verdict: r.verdict, Commit: r.commit,
			ReviewID: int64(100 + i), URL: "https://github.com/acme/widgets/pull/12", At: at,
		}
		if err := f.store.SaveRunReview(t.Context(), runID, review); err != nil {
			t.Fatalf("save review %d: %v", i, err)
		}
		if i < len(reviews)-1 {
			endedDone(t, f, runID, "")
			continue
		}
		done, err := run.NewEntry(run.KindDone, map[string]string{}, at)
		if err != nil {
			t.Fatal(err)
		}
		finish := run.Finish{Summary: "Reviewed.", Short: "reviewed", Next: station}
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, run.WaitStation{}, at); err != nil {
			t.Fatalf("finish run %d: %v", i, err)
		}
	}
}

// requiringStations makes f's factory check → end on done, which requires approved, or → build on other.
func requiringStations(t *testing.T, f fixture, approved ...string) {
	t.Helper()
	withStations(t, f,
		station("check", definition.Next{
			Outcomes: map[string]string{"done": run.End, "other": "build"},
			Requires: map[string]*definition.Requires{"done": {Approved: approved}},
		}),
		station("build", to(run.End)),
	)
}

// mainRuns are G-1's runs that the runner started, leaving out those keepReviews stored.
func mainRuns(t *testing.T, f fixture, kept int) []visit {
	t.Helper()
	return visitsOf(t, f, 1)[kept:]
}

func TestFinish_RefusesAnExitWhoseApprovalIsMissingNamingOnlyTheMissingIdentity(t *testing.T) {
	// Given G-1 at check, whose done requires altair's and polaris's approval, with only altair's approve kept, and
	// an agent that finishes with done, then stops
	f := newFixture(t, "")
	requiringStations(t, f, "altair", "polaris")
	keepReviews(t, f, "check", keptReview{"altair", "approve", "aaa"})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, `finish '{"outcome":"done","summary":"Did it.","short":"did it"}' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered an error naming polaris and not altair, listing the outcome other, and G-1 stays at check
	answer := readToolAnswer(t, out)
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "polaris") || strings.Contains(text, "altair") ||
		!strings.Contains(text, "`other`: the ticket goes to **Build**") {
		t.Errorf("answer = %+v, want isError naming polaris and not altair, listing other", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" {
		t.Errorf("G-1 at %q, want check", d.Item.Station)
	}
}

func TestFinish_TakesAnotherOutcomeAfterARefusedExitWithoutUsingATry(t *testing.T) {
	// Given G-1 at check, whose done requires polaris's approval, which is not kept, and an agent that finishes with
	// done three times, then with other
	f := newFixture(t, "")
	requiringStations(t, f, "polaris")
	done := `finish '{"outcome":"done","summary":"Did it.","short":"did it"}'`
	scriptedClaude(t, done+"\n"+done+"\n"+done+"\n"+finishWith("other"), "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run is done with other and G-1 moved on to build
	want := []visit{
		{Station: "check", Number: 1, Status: run.Done, Outcome: "other", Next: "build"},
		{Station: "build", Number: 1, Status: run.Done, Next: run.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_LeavesThroughAnExitWhoseRequiresIsEmpty(t *testing.T) {
	// Given G-1 at check, whose done has requires: {}, and an agent that finishes with done
	f := newFixture(t, "")
	withStations(t, f, station("check", definition.Next{
		Outcomes: map[string]string{"done": run.End, "other": "check"},
		Requires: map[string]*definition.Requires{"done": {}},
	}))
	scriptedClaude(t, finishWith("done"))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with done, leading to end
	want := []visit{{Station: "check", Number: 1, Status: run.Done, Outcome: "done", Next: run.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

// singleExitToMerge makes f's factory check → merge, its single exit requiring altair's approval, → end.
func singleExitToMerge(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		station("check", definition.Next{
			Station: "merge", Requires: map[string]*definition.Requires{"": {Approved: []string{"altair"}}},
		}),
		station("merge", to(run.End)),
	)
}

func TestFinish_KeepsAnApprovalOnAnEarlierCommitAfterThePRMoved(t *testing.T) {
	// Given G-1 at check, whose single exit to merge requires altair's approval, with altair's approve kept on
	// commit aaa and a later review by vega on the new head bbb, and an agent that finishes
	f := newFixture(t, "")
	singleExitToMerge(t, f)
	keepReviews(t, f, "check", keptReview{"altair", "approve", "aaa"}, keptReview{"vega", "comment", "bbb"})
	scriptedClaude(t, "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run, its second visit after the reviewing ones, went on to merge
	want := []visit{
		{Station: "check", Number: 2, Status: run.Done, Next: "merge"},
		{Station: "merge", Number: 1, Status: run.Done, Next: run.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 2)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAnExitOnceTheApproverLaterRequestedChanges(t *testing.T) {
	// Given G-1 at check, whose single exit to merge requires altair's approval, with altair's approve on aaa and
	// then its request_changes on bbb kept, and an agent that finishes, then stops
	f := newFixture(t, "")
	singleExitToMerge(t, f)
	keepReviews(t, f, "check", keptReview{"altair", "approve", "aaa"}, keptReview{"altair", "request_changes", "bbb"})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, `finish '`+`{"summary":"Did it.","short":"did it"}`+`' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered an error saying altair requested changes, and G-1 stays at check
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "altair requested changes") {
		t.Errorf("answer = %+v, want isError saying altair requested changes", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" {
		t.Errorf("G-1 at %q, want check", d.Item.Station)
	}
}
