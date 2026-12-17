package run_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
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
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
	f.runner.Pulls = githubClient(t, gh)
	f.runner.MayMerge = []string{"acme/widgets"}
	withStations(t, f,
		reviewStation("merge", "review"),
		definition.Station{Name: "merge", Tools: []definition.Tool{{Name: "merge_pr"}}, Next: to(run.End)},
	)
	setPR(t, f, 5)
	subs, labels := withCloseOut(t, f)
	return f, gh, subs, labels
}

// reviewThenMerge runs G-1's review agent, which passes, then sets PR #5's head to abc and runs G-1's merge agent,
// which calls merge_pr and then finish.
func reviewThenMerge(t *testing.T, f fixture, gh *mergeGitHub) {
	t.Helper()
	scriptedClaude(t, "finish '"+passArgs+"'", "tool merge_pr '{}'\nfinish_ok")
	runOnce(t, f.runner)
	gh.setPull(mergePull(branch, "open", false))
	runOnce(t, f.runner)
}

func TestMergeStation_MergesTheReviewedHeadAndClosesOutTheWorkItem(t *testing.T) {
	// Given G-1 at review with PR #5 at head abc, approved by a person with green checks
	f, gh, subs, labels := mergeLineFixture(t, "abc")

	// When the review agent passes and the merge agent calls merge_pr, then finish
	reviewThenMerge(t, f, gh)

	// Then PR #5 was squash-merged pinned to abc, G-1 is done at end, and #7 and #8 are closed with factory:done on #7
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	want := []visit{
		{Station: "review", Number: 1, Status: run.Done, Outcome: "pass", Next: "merge"},
		{Station: "merge", Number: 1, Status: run.Done, Next: run.End},
	}
	if diff := cmp.Diff(want, visitsOf(t, f, "G", 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	assertDoneAtEnd(t, f)
	assertClosedOut(t, subs, labels)
}

func TestMergeStation_DoesNotMergeAHeadPushedAfterTheReview(t *testing.T) {
	// Given G-1 at review with PR #5 at an earlier head old, approved by a person at abc with green checks
	f, gh, subs, _ := mergeLineFixture(t, "old")

	// When the review agent passes, the PR's head moves to abc, and the merge agent calls merge_pr, then finish
	reviewThenMerge(t, f, gh)

	// Then no merge was asked of GitHub, G-1's merge run did not reach end, and no issue was closed
	if got := gh.mergesAsked(); len(got) != 0 {
		t.Errorf("merges asked = %v, want none", got)
	}
	visits := visitsOf(t, f, "G", 1)
	if last := visits[len(visits)-1]; last.Station != "merge" || last.Next == run.End {
		t.Errorf("G-1's latest run = %+v, want a merge run not toward end", last)
	}
	if got := closed(t, subs); len(got) != 0 {
		t.Errorf("issues closed = %v, want none", got)
	}
}
