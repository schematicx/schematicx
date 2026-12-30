package engine_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// mergeLineFixture is G-1 at review, whose pass leads to merge, which lists merge_pr and leads to end, with its PR #5
// open at head reviewHead in a repo the factory may merge once a person approved. alice, trusted, approved head abc,
// and its checks succeeded. Issue #7 has an open sub-issue #8 and a closed one #9.
func mergeLineFixture(t *testing.T, reviewHead string) (fixture, *mergeGitHub, *subIssuesGitHub, *fakeLabeler) {
	t.Helper()
	pull := mergePull(branch, "open", false)
	pull["head"] = map[string]any{"sha": reviewHead, "ref": branch}
	gh := &mergeGitHub{
		pull: pull, files: map[string]string{"main": mergesAfterApproval},
		reviews:   []map[string]any{ghReview("alice", "APPROVED", "abc")},
		checkRuns: [][]map[string]any{{checkRun("build", "completed", "success")}},
	}
	f := newFixture(t, "")
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice"})
	f.engine.Pulls = githubClient(t, gh)
	f.engine.MayMerge = []string{"acme/widgets"}
	withStations(t, f,
		reviewStation("merge", "review"),
		factory.Station{
			Name: "merge", Tools: []factory.Tool{{Name: "merge_pr"}},
			Next: factory.Next{Station: factory.End, Requires: mergeConditions()},
		},
	)
	setPR(t, f, 5)
	subs, labels := withCloseOut(t, f)
	return f, gh, subs, labels
}

// reviewThenMerge runs G-1's review, which reads PR #5 and passes, then its merge agent, which calls merge_pr.
func reviewThenMerge(t *testing.T, f fixture, gh *mergeGitHub) {
	t.Helper()
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+passArgs+"'", "tool merge_pr '{}'\nfinish_ok")
	runOnce(t, f.engine)
	gh.setPull(mergePull(branch, "open", false))
	runOnce(t, f.engine)
}

func TestMergeStation_MergesTheReviewedHeadAndClosesOutTheWorkItem(t *testing.T) {
	t.Parallel()

	// Given G-1 at review with PR #5 at head abc, approved by a person with green checks
	f, gh, subs, labels := mergeLineFixture(t, "abc")

	// When the review agent passes and the merge agent calls merge_pr, then finish
	reviewThenMerge(t, f, gh)

	// Then PR #5 was squash-merged pinned to abc, G-1 is done at end, and #7 and #8 are closed with factory:done on #7
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "pass", Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: factory.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	assertDoneAtEnd(t, f)
	assertClosedOut(t, subs, labels)
}

func TestMergeStation_MergesAHeadPushedAfterTheReviewOnceAPersonApprovesIt(t *testing.T) {
	t.Parallel()

	// Given G-1 at review with PR #5 at an earlier head old, and a person's approval and green checks at abc
	f, gh, subs, labels := mergeLineFixture(t, "old")
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+passArgs+"'", "tool merge_pr '{}'\nfinish_ok",
		"tool merge_pr '{}'\nfinish_ok")

	// When the review agent passes old, merge is held for an approval at old, and the PR's head then moves to abc
	runOnce(t, f.engine)
	gh.setPull(mergePull(branch, "open", false))
	if err := f.engine.CheckWaits(t.Context()); err != nil {
		t.Fatalf("CheckWaits: %v", err)
	}
	runOnce(t, f.engine)

	// Then PR #5 was squash-merged pinned to abc, G-1 is done at end, and #7 and #8 are closed
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	assertDoneAtEnd(t, f)
	assertClosedOut(t, subs, labels)
}

func TestMergeStation_SendsAWorkItemWhoseChecksFailedWhileHeldBackToBuild(t *testing.T) {
	t.Parallel()

	// Given G-1 at review with PR #5 at head abc in a repo the factory may merge without approval, its test check
	// running on the first two reads (read_pr's and merge_pr's) and failed on the next, and a merge station whose
	// check_failed outcome leads to build
	pull := mergePull(branch, "open", false)
	gh := &mergeGitHub{
		pull: pull, files: map[string]string{"main": mergesWithoutReview},
		checkRuns: [][]map[string]any{
			{checkRun("test", "in_progress", "")},
			{checkRun("test", "in_progress", "")},
			{checkRun("test", "completed", "failure")},
		},
	}
	f := newFixture(t, "")
	f.engine.Pulls = githubClient(t, gh)
	f.engine.MayMerge = []string{"acme/widgets"}
	f.engine.Trust = github.NewTrust("factory-bot", nil)
	withStations(t, f,
		reviewStation("merge", "build"),
		factory.Station{
			Name: "merge", Tools: []factory.Tool{{Name: "merge_pr"}},
			Next: factory.Next{
				Outcomes: map[string]string{"merged": factory.End, "check_failed": "build"},
				Requires: map[string]*factory.Requires{"merged": mergeConditions()[""]},
			},
		},
		factory.Station{Name: "build", Next: to("review")},
	)
	setPR(t, f, 5)
	scriptedClaude(t, f.engine, "tool read_pr '{}'\nfinish '"+passArgs+"'", "tool merge_pr '{}'",
		"tool merge_pr '{}'\n"+finishWith("check_failed"))

	// When the review agent passes, the merge agent's merge_pr finds the check running, the engine checks the waits
	// once it failed, and the next merge agent's merge_pr is refused for it and finishes with check_failed
	runOnce(t, f.engine)
	runOnce(t, f.engine)
	checkWaits(t, f.engine)
	runOnce(t, f.engine)

	// Then G-1 was held at merge with no agent, came back to merge under a second agent, and went on to build with
	// nothing merged
	want := []visit{
		{Station: "review", Number: 1, Status: factory.RunDone, Outcome: "pass", Next: "merge"},
		{Station: "merge", Number: 1, Status: factory.RunDone, Next: "merge"},
		{Station: "merge", Number: 2, Status: factory.RunDone, Outcome: "check_failed", Next: "build"},
	}
	visits := visitsOf(t, f, 1)
	if len(visits) < len(want) {
		t.Fatalf("runs = %+v, want at least %d", visits, len(want))
	}
	if diff := cmp.Diff(want, visits[:len(want)]); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "build" || d.WaitFor != "" {
		t.Errorf("G-1 at %s waiting for %q, want at build with no wait", d.Item.Station, d.WaitFor)
	}
	if got := gh.mergesAsked(); len(got) != 0 {
		t.Errorf("merges asked = %v, want none", got)
	}
}
