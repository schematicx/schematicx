package run_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/run/fakeclaude"
)

// Recreates MergeCloseout.closeOut and the merge station's finish check of the old engine at 723c29a5.

const notMergedRefusal = "cannot leave Implement yet: pull request #5 is not merged; call merge_pr first"

// runMergeStation runs G-1's next agents, from a station that may list merge_pr, each with its script in turn, with
// PR #5 as G-1's.
func runMergeStation(t *testing.T, f fixture, scripts ...string) {
	t.Helper()
	setPR(t, f, 5)
	scriptedClaude(t, f.runner, scripts...)
	for range scripts {
		if err := f.runner.RunOnce(t.Context()); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	}
}

// finishInto is a claude script line that calls finish with fakeclaude.OKFinishArgs, its answer written to out.
func finishInto(out string) string {
	return "finish '" + fakeclaude.OKFinishArgs + "' '" + out + "'"
}

// withCloseOut gives f's runner a fake GitHub for G-1's issue #7 with an open sub-issue #8 and a closed one #9, and a
// labeler.
func withCloseOut(t *testing.T, f fixture) (*subIssuesGitHub, *fakeLabeler) {
	t.Helper()
	gh := newSubIssuesGitHub("Open part", "Closed part")
	gh.subs[1]["state"], gh.subs[1]["state_reason"] = "closed", "completed"
	labels := &fakeLabeler{}
	labelWith(t, f, labels, gh)
	return gh, labels
}

// closed is the issue paths of acme/widgets that gh saw closed, each with the state_reason it was closed with.
func closed(t *testing.T, gh *subIssuesGitHub) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, w := range gh.writes() {
		if w.Method != http.MethodPatch {
			continue
		}
		var in struct {
			State       string `json:"state"`
			StateReason string `json:"state_reason"`
		}
		if err := json.Unmarshal([]byte(w.Body), &in); err != nil {
			t.Fatalf("PATCH %s body %q: %v", w.Path, w.Body, err)
		}
		if in.State == "closed" {
			got[w.Path] = in.StateReason
		}
	}
	return got
}

// assertDoneAtEnd fails unless G-1's latest run is done toward end and G-1 waits for nothing.
func assertDoneAtEnd(t *testing.T, f fixture) {
	t.Helper()
	visits := visitsOf(t, f, 1)
	last := visits[len(visits)-1]
	if d := detail(t, f.store); last.Status != run.Done || last.Next != run.End || d.WaitFor != "" {
		t.Errorf("G-1's latest run %+v waiting for %q, want done toward end and no wait", last, d.WaitFor)
	}
}

// assertClosedOut fails unless issue #7 and its open sub-issue #8 were closed as completed, the closed #9 was left
// alone, and #7 got factory:done.
func assertClosedOut(t *testing.T, gh *subIssuesGitHub, labels *fakeLabeler) {
	t.Helper()
	want := map[string]string{
		"/repos/acme/widgets/issues/7": "completed",
		"/repos/acme/widgets/issues/8": "completed",
	}
	if diff := cmp.Diff(want, closed(t, gh)); diff != "" {
		t.Errorf("issues closed (-want +got):\n%s", diff)
	}
	if !slices.Contains(labels.recorded(), "add factory:done to acme/widgets#7") {
		t.Errorf("label calls = %v, want factory:done added to #7", labels.recorded())
	}
}

func TestFinish_RefusesLeavingTheMergeStationForEndWhileThePRIsOpen(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, the merge station, which leads to end, with its PR #5 open
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "open", false)}, "acme/widgets")
	withoutExitConditions(f)
	out := filepath.Join(t.TempDir(), "finish.json")

	// When the agent calls finish without merging
	runMergeStation(t, f, finishInto(out))

	// Then finish is refused naming the PR, and G-1 did not reach end
	answer := readToolAnswer(t, out)
	if !answer.IsError || answer.Content[0].Text != notMergedRefusal {
		t.Errorf("answer = %+v, want the error %q", answer, notMergedRefusal)
	}
	if d := detail(t, f.store); d.Item.Station != "implement" {
		t.Errorf("G-1 at %q, want implement", d.Item.Station)
	}
}

func TestFinish_LeavesTheMergeStationForEndOnceThePRIsMerged(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, the merge station, which leads to end, with its PR #5 merged
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "closed", true)}, "acme/widgets")
	withoutExitConditions(f)
	out := filepath.Join(t.TempDir(), "finish.json")

	// When the agent calls finish
	runMergeStation(t, f, finishInto(out))

	// Then finish is accepted and G-1's run is done toward end
	if answer := readToolAnswer(t, out); answer.IsError {
		t.Errorf("answer = %+v, want finish accepted", answer)
	}
	want := []visit{{Station: "implement", Number: 1, Status: run.Done, Next: run.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_LeavesAStationThatIsNotTheMergeStationForEndWithThePROpen(t *testing.T) {
	t.Parallel()

	// Given G-1 at docs, which leads to end, in a factory whose merge station is implement, with its PR #5 open
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "open", false)}, "acme/widgets")
	withStations(t, f, f.runner.Definition.Current().Factories[0].Stations[0],
		definition.Station{Name: "docs", Prompt: "Write the docs.", Next: to(run.End)})
	setStation(t, f, "docs")
	out := filepath.Join(t.TempDir(), "finish.json")

	// When the agent at docs calls finish
	runMergeStation(t, f, finishInto(out))

	// Then finish is accepted and G-1's run is done toward end
	if answer := readToolAnswer(t, out); answer.IsError {
		t.Errorf("answer = %+v, want finish accepted", answer)
	}
	want := []visit{{Station: "docs", Number: 1, Status: run.Done, Next: run.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestRunOnce_ClosesTheIssueAndItsOpenSubIssuesOnceMergePRMergedAndFinishReachedEnd(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement with its reviewed open PR #5 in a repo the factory merges without approval, and issue #7
	// with an open sub-issue #8 and a closed one #9
	f, _ := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	gh, labels := withCloseOut(t, f)

	// When the agent calls merge_pr, then finish
	runMergeStation(t, f, "tool merge_pr '{}'\nfinish_ok")

	// Then G-1 reached end and #7 and #8 were closed as completed, #9 left alone, with factory:done on #7
	assertDoneAtEnd(t, f)
	assertClosedOut(t, gh, labels)
}

func TestCheckWaits_ClosesOutAWorkItemHeldForRepoYAMLOnceAPersonMergesIt(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement because its PR #5 changes repo.yaml, its issue #7 with an open sub-issue #8 and a
	// closed one #9, and the PR then merged by a person
	f, pulls := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	pulls.changed = []map[string]string{{"filename": ".factory/repo.yaml"}}
	mergeRunOnce(t, f)
	gh, labels := withCloseOut(t, f)
	pulls.setPull(mergePull(branch, "closed", true))

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 reached end and #7 and #8 were closed as completed, #9 left alone, with factory:done on #7
	assertDoneAtEnd(t, f)
	assertClosedOut(t, gh, labels)
}

func TestCheckWaits_ClosesOutAWorkItemHeldForApprovalOnceAPersonMergesItAndTheStationFinishes(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for a person's approval of PR #5, its issue #7 with an open sub-issue #8 and a
	// closed one #9, and the PR then merged by a person
	f, pulls := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	mergeRunOnce(t, f)
	gh, labels := withCloseOut(t, f)
	pulls.setPull(mergePull(branch, "closed", true))

	// When the runner checks the waits and G-1's next agent at implement calls merge_pr, then finish
	checkWaits(t, f.runner)
	runMergeStation(t, f, "tool merge_pr '{}'\nfinish_ok")

	// Then G-1 reached end and #7 and #8 were closed as completed, #9 left alone, with factory:done on #7
	assertDoneAtEnd(t, f)
	assertClosedOut(t, gh, labels)
}

func TestFinish_RefusesLeavingTheMergeStationForEndWithoutAPR(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, the merge station, which leads to end, with no PR
	f := mergePRFixture(t, &mergeGitHub{}, "acme/widgets")
	withoutExitConditions(f)
	gh, _ := withCloseOut(t, f)
	out := filepath.Join(t.TempDir(), "finish.json")
	scriptedClaude(t, f.runner, finishInto(out))

	// When the agent calls finish
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then finish is refused, G-1 did not reach end and no issue was closed
	const want = "cannot leave Implement yet: the work item has no pull request, so nothing is merged"
	if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if d := detail(t, f.store); d.Item.Station != "implement" {
		t.Errorf("G-1 at %q, want implement", d.Item.Station)
	}
	if got := closed(t, gh); len(got) != 0 {
		t.Errorf("issues closed = %v, want none", got)
	}
}

func TestRunOnce_ClosesAnOpenSubIssueInAnotherServedRepoInItsOwnRepo(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement with its reviewed open PR #5 in a repo the factory merges without approval, and issue #7
	// with an open sub-issue #8 that lives in acme/other, which the factory serves too
	f, _ := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	gh, _ := withCloseOut(t, f)
	gh.subs[0]["repository_url"] = "https://api.github.com/repos/acme/other"
	serveOther(t, f)

	// When the agent calls merge_pr, then finish
	runMergeStation(t, f, "tool merge_pr '{}'\nfinish_ok")

	// Then #7 was closed in acme/widgets and #8 in acme/other, and acme/widgets#8 was left alone
	want := map[string]string{
		"/repos/acme/widgets/issues/7": "completed",
		"/repos/acme/other/issues/8":   "completed",
	}
	if diff := cmp.Diff(want, closed(t, gh)); diff != "" {
		t.Errorf("issues closed (-want +got):\n%s", diff)
	}
}

func TestRunOnce_LeavesOpenASubIssueInARepoTheFactoryDoesNotServe(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement with its reviewed open PR #5 in a repo the factory merges without approval, and issue #7
	// with an open sub-issue #8 that lives in acme/other, which the factory doesn't serve
	f, _ := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	gh, _ := withCloseOut(t, f)
	gh.subs[0]["repository_url"] = "https://api.github.com/repos/acme/other"

	// When the agent calls merge_pr, then finish
	runMergeStation(t, f, "tool merge_pr '{}'\nfinish_ok")

	// Then only #7 was closed, and nothing was closed in acme/other
	want := map[string]string{"/repos/acme/widgets/issues/7": "completed"}
	if diff := cmp.Diff(want, closed(t, gh)); diff != "" {
		t.Errorf("issues closed (-want +got):\n%s", diff)
	}
}

func TestRunOnce_ClosesOutAWorkItemThatReachesEndThroughAStationAfterTheMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, the merge station, which leads to verify and verify to end, with its reviewed open PR #5
	// in a repo the factory merges without approval, and issue #7 with an open sub-issue #8 and a closed one #9
	f, _ := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	factory := &f.runner.Definition.Current().Factories[0]
	factory.Stations[0].Next = definition.Next{
		Station: "verify", Requires: map[string]*definition.Requires{"": {}},
	}
	factory.Stations = append(factory.Stations,
		definition.Station{Name: "verify", Prompt: "Verify the merge.", Next: to(run.End)})
	gh, labels := withCloseOut(t, f)

	// When the agent at implement calls merge_pr, then finish, and the agent at verify finishes
	runMergeStation(t, f, "tool merge_pr '{}'\nfinish_ok", "finish_ok")

	// Then G-1 reached end and #7 and #8 were closed as completed, #9 left alone, with factory:done on #7
	assertDoneAtEnd(t, f)
	assertClosedOut(t, gh, labels)
}

func TestRunOnce_DoesNotCloseOutAWorkItemThatReachesEndWithItsPROpen(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, the merge station, which leads to verify and verify to end, with its PR #5 open, and
	// issue #7 with an open sub-issue #8
	f := mergePRFixture(t, &mergeGitHub{pull: mergePull(branch, "open", false)}, "acme/widgets")
	withStations(t, f, definition.Station{
		Name: "implement", Tools: []definition.Tool{{Name: "merge_pr"}}, Next: to("verify"),
	}, definition.Station{Name: "verify", Next: to(run.End)})
	gh, _ := withCloseOut(t, f)

	// When the agent at implement finishes without merging, and the agent at verify finishes
	runMergeStation(t, f, "finish_ok", "finish_ok")

	// Then G-1 reached end and no issue was closed
	assertDoneAtEnd(t, f)
	if got := closed(t, gh); len(got) != 0 {
		t.Errorf("issues closed = %v, want none", got)
	}
}

// withoutExitConditions drops the conditions on the exit of f's implement station, so finish judges only the merge.
func withoutExitConditions(f fixture) {
	f.runner.Definition.Current().Factories[0].Stations[0].Next.Requires = nil
}
