package run_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

// keptReview is a review an earlier run of G-1 posted as identity on commit, verdict being review_pr's.
type keptReview struct {
	identity, verdict, commit string
}

// keepReviews stores each review as posted by its own earlier run of G-1 at check, oldest first and each a minute
// after the one before, and leaves G-1 queued at check.
func keepReviews(t *testing.T, f fixture, reviews ...keptReview) {
	t.Helper()
	keepReviewsAt(t, f, "check", reviews...)
}

// keepReviewsAt keeps reviews as keepReviews does and leaves G-1 queued at station.
func keepReviewsAt(t *testing.T, f fixture, station string, reviews ...keptReview) {
	t.Helper()
	for i, r := range reviews {
		at := now.Add(time.Duration(i-len(reviews)) * time.Minute)
		start, err := run.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, at)
		if err != nil {
			t.Fatal(err)
		}
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
		if err != nil {
			t.Fatalf("start run %d: %v", i, err)
		}
		review := factory.PostedReview{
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
		done, err := run.NewEntry(factory.KindDone, map[string]string{}, at)
		if err != nil {
			t.Fatal(err)
		}
		finish := factory.Finish{Summary: "Reviewed.", Short: "reviewed", Next: station}
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, factory.Arrival{Station: finish.Next}, at); err != nil {
			t.Fatalf("finish run %d: %v", i, err)
		}
	}
}

// requiringStations makes f's factory check → end on done, which requires approved, or → build on other.
func requiringStations(t *testing.T, f fixture, approved ...string) {
	t.Helper()
	withStations(t, f,
		station("check", factory.Next{
			Outcomes: map[string]string{"done": factory.End, "other": "build"},
			Requires: map[string]*factory.Requires{"done": {Approved: approved}},
		}),
		station("build", to(factory.End)),
	)
}

// mainRuns are G-1's runs that the runner started, leaving out those keepReviews stored.
func mainRuns(t *testing.T, f fixture, kept int) []visit {
	t.Helper()
	return visitsOf(t, f, 1)[kept:]
}

func TestFinish_RefusesAnExitWhoseApprovalIsMissingNamingOnlyTheMissingIdentity(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires altair's and polaris's approval, with only altair's approve kept, and
	// an agent that finishes with done, then stops
	f := newFixture(t, "")
	requiringStations(t, f, "altair", "polaris")
	keepReviews(t, f, keptReview{"altair", "approve", "aaa"})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '{"outcome":"done","summary":"Did it.","short":"did it"}' '`+out+"'")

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
	t.Parallel()

	// Given G-1 at check, whose done requires polaris's approval, which is not kept, and an agent that finishes with
	// done three times, then with other
	f := newFixture(t, "")
	requiringStations(t, f, "polaris")
	done := `finish '{"outcome":"done","summary":"Did it.","short":"did it"}'`
	scriptedClaude(t, f.runner, done+"\n"+done+"\n"+done+"\n"+finishWith("other"), "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run is done with other and G-1 moved on to build
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "other", Next: "build"},
		{Station: "build", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_LeavesThroughAnExitWhoseRequiresIsEmpty(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done has requires: {}, and an agent that finishes with done
	f := newFixture(t, "")
	withStations(t, f, station("check", factory.Next{
		Outcomes: map[string]string{"done": factory.End, "other": "check"},
		Requires: map[string]*factory.Requires{"done": {}},
	}))
	scriptedClaude(t, f.runner, finishWith("done"))

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the run is done with done, leading to end
	want := []visit{{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

// singleExitToMerge makes f's factory check → merge, its single exit requiring altair's approval, → end.
func singleExitToMerge(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		station("check", factory.Next{
			Station: "merge", Requires: map[string]*factory.Requires{"": {Approved: []string{"altair"}}},
		}),
		station("merge", to(factory.End)),
	)
}

func TestFinish_KeepsAnApprovalOnAnEarlierCommitAfterThePRMoved(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose single exit to merge requires altair's approval, with altair's approve kept on
	// commit aaa and a later review by vega on the new head bbb, and an agent that finishes
	f := newFixture(t, "")
	singleExitToMerge(t, f)
	keepReviews(t, f, keptReview{"altair", "approve", "aaa"}, keptReview{"vega", "comment", "bbb"})
	scriptedClaude(t, f.runner, "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run, its second visit after the reviewing ones, went on to merge
	want := []visit{
		{Station: "check", Number: 2, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, mainRuns(t, f, 2)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAnExitOnceTheApproverLaterRequestedChanges(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose single exit to merge requires altair's approval, with altair's approve on aaa and
	// then its request_changes on bbb kept, and an agent that finishes, then stops
	f := newFixture(t, "")
	singleExitToMerge(t, f)
	keepReviews(t, f, keptReview{"altair", "approve", "aaa"}, keptReview{"altair", "request_changes", "bbb"})
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '`+`{"summary":"Did it.","short":"did it"}`+`' '`+out+"'")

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

// passingStations makes f's factory check → merge, its single exit requiring that review passed, with review a review
// station leading back to check, and G-1 at check with PR #12 open at head on the fake GitHub.
func passingStations(t *testing.T, f fixture, head string) {
	t.Helper()
	withStations(t, f,
		station("check", factory.Next{
			Station: "merge", Requires: map[string]*factory.Requires{"": {Passed: []string{"review"}}},
		}),
		reviewStation("check", "check"),
		station("merge", to(factory.End)),
	)
	setPR(t, f, 12)
	headFile := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(headFile, []byte(head+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gh := &failingGitHub{}
	gh.state, gh.threads, gh.headFile = "open", reviewThreadsAnswer(), headFile
	f.runner.Pulls = githubClient(t, gh)
}

// keepReviewRuns stores a done run of G-1 at review for each reviewed head, oldest first and each a minute after the
// one before: one that passed on the head, or one that found changes for "". Each but the last leads to the next
// review, so the queued run there is the next one stored; the last leads to check, where G-1 is left.
func keepReviewRuns(t *testing.T, f fixture, reviewedHeads ...string) {
	t.Helper()
	for i, head := range reviewedHeads {
		at := now.Add(time.Duration(i-len(reviewedHeads)) * time.Minute)
		if i == 0 {
			setStation(t, f, "review")
		}
		start, err := run.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, at)
		if err != nil {
			t.Fatal(err)
		}
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at, start)
		if err != nil {
			t.Fatalf("start run %d: %v", i, err)
		}
		done, err := run.NewEntry(factory.KindDone, map[string]string{}, at)
		if err != nil {
			t.Fatal(err)
		}
		finish := factory.Finish{Summary: "Reviewed.", Short: "reviewed", Outcome: "pass", Next: "check", ReviewedHead: head}
		if head == "" {
			finish.Outcome = "changes"
		}
		if i < len(reviewedHeads)-1 {
			finish.Next = "review"
		}
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, factory.Arrival{Station: finish.Next}, at); err != nil {
			t.Fatalf("finish run %d: %v", i, err)
		}
	}
	setStation(t, f, "check")
}

// checkRuns are G-1's runs at check and merge, leaving out those at review.
func checkRuns(t *testing.T, f fixture) []visit {
	t.Helper()
	var visits []visit
	for _, v := range visitsOf(t, f, 1) {
		if v.Station != "review" {
			visits = append(visits, v)
		}
	}
	return visits
}

func TestFinish_RefusesAnExitRequiringAPassWhenTheStationHasNotReviewed(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose exit requires that review passed, with no run at review, and an agent that finishes,
	// then stops
	f := newFixture(t, "")
	passingStations(t, f, "aaa")
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '{"summary":"Did it.","short":"did it"}' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered an error naming review, and G-1 stays at check
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "review has not finished a review") {
		t.Errorf("answer = %+v, want isError saying review has not finished a review", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" {
		t.Errorf("G-1 at %q, want check", d.Item.Station)
	}
}

func TestFinish_LeavesThroughAnExitRequiringAPassOnceTheReviewPassed(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose exit requires that review passed, with a review that passed on head aaa, and an
	// agent that finishes
	f := newFixture(t, "")
	passingStations(t, f, "aaa")
	keepReviewRuns(t, f, "aaa")
	scriptedClaude(t, f.runner, "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run went on to merge
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, checkRuns(t, f)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_CountsAMainLineReviewThatPassedTowardAStationBeforeMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 at review, whose pass leads to check, whose exit requires that review passed, with PR #12 at head aaa
	f := newFixture(t, "")
	passingStations(t, f, "aaa")
	setStation(t, f, "review")
	scriptedClaude(t, f.runner, "tool read_pr '{}'\nfinish '"+passArgs+"'", "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run went on to merge
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, checkRuns(t, f)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_KeepsAPassOnAnEarlierCommitAfterThePRMoved(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose exit requires that review passed, with a review that passed on aaa while PR #12's
	// head is now bbb, and an agent that finishes
	f := newFixture(t, "")
	passingStations(t, f, "bbb")
	keepReviewRuns(t, f, "aaa")
	scriptedClaude(t, f.runner, "finish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then check's run went on to merge
	want := []visit{
		{Station: "check", Number: 1, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, checkRuns(t, f)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAnExitRequiringAPassOnceTheLatestReviewSentTheWorkItemBack(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose exit requires that review passed, with a review that passed on aaa and a later one
	// that sent G-1 back with changes, and an agent that finishes, then stops
	f := newFixture(t, "")
	passingStations(t, f, "aaa")
	keepReviewRuns(t, f, "aaa", "")
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '{"summary":"Did it.","short":"did it"}' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered an error saying review did not pass, and G-1 stays at check
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "review did not pass in its latest review") {
		t.Errorf("answer = %+v, want isError saying review did not pass", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" {
		t.Errorf("G-1 at %q, want check", d.Item.Station)
	}
}

func TestFinish_NamesEveryUnmetConditionOfAnExit(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose exit requires altair's approval and that review passed, with neither, and an agent
	// that finishes, then stops
	f := newFixture(t, "")
	passingStations(t, f, "aaa")
	check := &f.runner.Definition.Current().Factories[0].Stations[0]
	check.Next.Requires[""].Approved = []string{"altair"}
	out := filepath.Join(t.TempDir(), "answer")
	scriptedClaude(t, f.runner, `finish '{"summary":"Did it.","short":"did it"}' '`+out+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish answered an error naming both altair and review
	answer := readToolAnswer(t, out)
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "altair has not approved") ||
		!strings.Contains(text, "review has not finished a review") {
		t.Errorf("answer = %+v, want isError naming altair and review", answer)
	}
}
