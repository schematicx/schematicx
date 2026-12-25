package run_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

// reviewsWaitFixture is G-1 held at review, which waits for pr_merged, with its open PR #5 on the fake GitHub gh.
func reviewsWaitFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	review := station("review", to("deploy"))
	review.WaitsFor = run.WaitPRMerged
	withStations(t, f, review, station("deploy", to(run.End)))
	setPR(t, f, 5)
	gh.pull = mergePull(branch, "open", false)
	f.runner.Pulls = githubClient(t, gh)
	finishHeld(t, f)
	return f
}

func bobApproved() run.PullRequestReview {
	return run.PullRequestReview{Login: "bob", Name: "bob", Kind: run.ReviewerPerson, State: run.ReviewApproved}
}

func TestCheckWaits_StoresANewReviewAndTellsTheSubscribersWhileWaitingForTheMerge(t *testing.T) {
	// Given G-1 held at review for pr_merged after a pass that saw no reviews, then bob's approval of PR #5, and a
	// watch on every work item
	gh := &mergeGitHub{}
	f := reviewsWaitFixture(t, gh)
	checkWaits(t, f.runner)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	changes := watchChanges(f.runner)

	// When the waits are checked
	checkWaits(t, f.runner)

	// Then G-1's PR has bob's approval, G-1 was told as changed, and G-1 still waits for the merge
	if diff := cmp.Diff([]run.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "review" || d.WaitFor != run.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_KeepsTheStoredReviewsAndWaitingWhenGitHubsReviewsCannotBeRead(t *testing.T) {
	// Given G-1 held at review for pr_merged after a pass that stored bob's approval, then GitHub failing to answer
	// the PR's reviews
	gh := &mergeGitHub{}
	f := reviewsWaitFixture(t, gh)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	checkWaits(t, f.runner)
	gh.mu.Lock()
	gh.reviewsDown = true
	gh.mu.Unlock()

	// When the waits are checked
	checkWaits(t, f.runner)

	// Then G-1's PR still has bob's approval and G-1 still waits for the merge
	d := detail(t, f.store)
	if diff := cmp.Diff([]run.PullRequestReview{bobApproved()}, d.PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
	if d.Item.Station != "review" || d.WaitFor != run.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_LeavesOutARequiredReviewerWhoHasNeitherReviewedNorBeenRequested(t *testing.T) {
	// Given G-1 held at check until coderabbit approves, and only bob's approval on PR #5
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	finishDoneOnce(t, f)

	// When the waits are checked
	checkWaits(t, f.runner)

	// Then G-1's PR has bob alone as reviewer
	if diff := cmp.Diff([]run.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestMergePR_StoresThePRsReviewersAsGitHubGivesThemAtTheMerge(t *testing.T) {
	// Given G-1 at implement, which lists merge_pr, and its PR #5 already merged after bob's approval
	gh := &mergeGitHub{pull: mergePull(branch, "closed", true)}
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	f := mergePRFixture(t, gh, "acme/widgets")

	// When its agent calls merge_pr
	callMergePR(t, f, 5, "{}")

	// Then G-1's PR has bob's approval
	if diff := cmp.Diff([]run.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}
