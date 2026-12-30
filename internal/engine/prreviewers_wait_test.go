package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// reviewsWaitFixture is G-1 held at review, which waits for pr_merged, with its open PR #5 on the fake GitHub gh.
func reviewsWaitFixture(t *testing.T, gh *mergeGitHub) fixture {
	t.Helper()
	f := newFixture(t, "")
	review := station("review", to("deploy"))
	review.WaitsFor = factory.WaitPRMerged
	withStations(t, f, review, station("deploy", to(factory.End)))
	setPR(t, f, 5)
	gh.pull = mergePull(branch, "open", false)
	f.engine.Pulls = githubClient(t, gh)
	finishHeld(t, f)
	return f
}

func bobApproved() factory.PullRequestReview {
	return factory.PullRequestReview{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved}
}

func TestCheckWaits_StoresANewReviewAndTellsTheSubscribersWhileWaitingForTheMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review for pr_merged after a pass that saw no reviews, then bob's approval of PR #5, and a
	// watch on every work item
	gh := &mergeGitHub{}
	f := reviewsWaitFixture(t, gh)
	checkWaits(t, f.engine)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	changes := watchChanges(f.engine)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR has bob's approval, G-1 was told as changed, and G-1 still waits for the merge
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.Item.Station != "review" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_KeepsTheStoredReviewsAndWaitingWhenGitHubsReviewsCannotBeRead(t *testing.T) {
	t.Parallel()

	// Given G-1 held at review for pr_merged after a pass that stored bob's approval, then GitHub failing to answer
	// the PR's reviews
	gh := &mergeGitHub{}
	f := reviewsWaitFixture(t, gh)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	checkWaits(t, f.engine)
	gh.mu.Lock()
	gh.reviewsDown = true
	gh.mu.Unlock()

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR still has bob's approval and G-1 still waits for the merge
	d := detail(t, f.store)
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, d.PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
	if d.Item.Station != "review" || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("G-1 at %q waiting for %q, want review waiting for pr_merged", d.Item.Station, d.WaitFor)
	}
}

func TestCheckWaits_LeavesOutARequiredReviewerWhoHasNeitherReviewedNorBeenRequested(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check until coderabbit approves, and only bob's approval on PR #5
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	finishDoneOnce(t, f)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR has bob alone as reviewer
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestMergePR_StoresThePRsReviewersAsGitHubGivesThemAtTheMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 at implement, which lists merge_pr, and its PR #5 already merged after bob's approval
	gh := &mergeGitHub{pull: mergePull(branch, "closed", true)}
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	f := mergePRFixture(t, gh, "acme/widgets")

	// When its agent calls merge_pr
	callMergePR(t, f, 5, "{}")

	// Then G-1's PR has bob's approval
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func carolRequestedChanges() map[string]any {
	return ghReview("carol", "CHANGES_REQUESTED", "abc")
}

func TestCheckWaits_StoresANewReviewOfAWorkItemThatNoWaitHolds(t *testing.T) {
	t.Parallel()

	// Given G-1 running at implement with its open PR #5, no wait, bob's approval on it and a watch on every work item
	gh := &mergeGitHub{pull: mergePull(branch, "open", false)}
	f := mergePRFixture(t, gh)
	startRunningRun(t, f)
	setPR(t, f, 5)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	changes := watchChanges(f.engine)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR has bob's approval and G-1 was told as changed
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
}

func TestMergePR_StoresTheReviewersAsGitHubGivesThemOnceItMerged(t *testing.T) {
	t.Parallel()

	// Given G-1's open PR #5, reviewed at its head abc, which merge_pr may merge, and bob's approval arriving with the
	// merge
	gh := &mergeGitHub{reviewsAtMerge: []map[string]any{ghReview("bob", "APPROVED", "abc")}}
	f := checksFixture(t, gh)

	// When its agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the PR merged and its reviewers are bob's approval
	if answer.Text != mergedAnswer {
		t.Fatalf("answer = %+v, want %q", answer, mergedAnswer)
	}
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsTheReviewersOfAMergedPRWhenAReviewFollowsTheMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 running at implement with PR #5 merged after bob's approval, a pass that saw it merged, and then
	// carol's request for changes
	gh := &mergeGitHub{pull: mergePull(branch, "closed", true)}
	f := mergePRFixture(t, gh)
	startRunningRun(t, f)
	setPR(t, f, 5)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	checkWaits(t, f.engine)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"), carolRequestedChanges())

	// When the waits are checked again
	checkWaits(t, f.engine)

	// Then G-1's PR keeps bob's approval alone, as at the merge
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_LeavesOutAReviewSubmittedAfterTheMergeOnTheFirstPassThatSeesIt(t *testing.T) {
	t.Parallel()

	// Given G-1 running at implement with PR #5 merged at 10:00 after bob's approval, and carol's comment at 10:02,
	// both on GitHub before any pass
	gh := &mergeGitHub{pull: mergePull(branch, "closed", true)}
	f := mergePRFixture(t, gh)
	startRunningRun(t, f)
	setPR(t, f, 5)
	carol := ghReview("carol", "COMMENTED", "abc")
	carol["submitted_at"] = "2026-12-01T10:02:00Z"
	gh.setReviews(ghReview("bob", "APPROVED", "abc"), carol)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then G-1's PR has bob's approval alone, as at the merge
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestMergePR_KeepsTheReviewersStoredAtTheMergeOnALaterCall(t *testing.T) {
	t.Parallel()

	// Given G-1's PR #5 already merged after bob's approval, a merge_pr call that stored that, then carol's request
	// for changes
	gh := &mergeGitHub{pull: mergePull(branch, "closed", true)}
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))
	f := mergePRFixture(t, gh, "acme/widgets")
	callMergePR(t, f, 5, "{}")
	gh.setReviews(ghReview("bob", "APPROVED", "abc"), carolRequestedChanges())

	// When its agent calls merge_pr again
	callMergePR(t, f, 5, "{}")

	// Then G-1's PR keeps bob's approval alone
	if diff := cmp.Diff([]factory.PullRequestReview{bobApproved()}, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

// requestedOnOpenPR is G-1 running with its open PR #5 on gh and bob's request stored; it returns the stored reviewers.
func requestedOnOpenPR(t *testing.T, f fixture) []factory.PullRequestReview {
	t.Helper()
	issue, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Label the button"}, now)
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, now.Add(-time.Hour), issue)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.engine.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	setPR(t, f, 5)
	requested := []factory.PullRequestReview{bobAs(factory.ReviewRequested, time.Time{})}
	if _, err := f.store.SetPullRequestReviews(t.Context(), runID, requested, false); err != nil {
		t.Fatalf("store bob's request: %v", err)
	}
	return requested
}

func endG1(t *testing.T, s *sqlite.Store) {
	t.Helper()
	done, err := factory.NewEntry(factory.KindDone, factory.EndData{Text: "Ended."}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.EndWorkItem(t.Context(), "G", 1, done, factory.Finish{Summary: "Ended.", Next: factory.End},
		now, nil); err != nil {
		t.Fatalf("end G-1: %v", err)
	}
}

func TestCheckWaits_ReadsNothingFromGitHubForAnEndedWorkItemsOpenPR(t *testing.T) {
	t.Parallel()

	// Given G-1 ended while its PR #5 is open with bob requested, and bob's approval on GitHub after the end
	gh := &mergeGitHub{pull: mergePull(branch, "open", false)}
	f := mergePRFixture(t, gh)
	requested := requestedOnOpenPR(t, f)
	endG1(t, f.store)
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then GitHub got no request and G-1's PR keeps bob's request
	if got := gh.recorded(); len(got) != 0 {
		t.Errorf("requests = %v, want none", got)
	}
	if diff := cmp.Diff(requested, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

// endsAfterListing is a store whose list of unwaited PRs is followed by end, as when a work item ends during a pass.
type endsAfterListing struct {
	*sqlite.Store
	end func()
}

func (s endsAfterListing) UnwaitedPullRequests(ctx context.Context) ([]factory.UnwaitedPullRequest, error) {
	prs, err := s.Store.UnwaitedPullRequests(ctx)
	s.end()
	return prs, err
}

func TestCheckWaits_ReadsNothingFromGitHubForAWorkItemEndedAfterThePassListedItsPR(t *testing.T) {
	t.Parallel()

	// Given G-1 with bob requested on its open PR #5, which ends once the pass has listed it, and PR #5 merged on
	// GitHub with bob's approval
	gh := &mergeGitHub{pull: mergePull(branch, "open", false)}
	f := mergePRFixture(t, gh)
	requested := requestedOnOpenPR(t, f)
	f.engine.WaitForCleanups()
	f.engine.Store = endsAfterListing{Store: f.store, end: func() { endG1(t, f.store) }}
	gh.setPull(mergePull(branch, "closed", true))
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then GitHub got no request and G-1's PR keeps bob's request
	if got := gh.recorded(); len(got) != 0 {
		t.Errorf("requests = %v, want none", got)
	}
	if diff := cmp.Diff(requested, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

// endsAfterPullRead is a GitHub client whose answer to a PR read is followed by end, as when a work item ends while
// its PR is read.
type endsAfterPullRead struct {
	engine.Pulls
	end func()
}

func (p endsAfterPullRead) PullRequest(ctx context.Context, repo string, number int) (github.PullRequest, error) {
	pr, err := p.Pulls.PullRequest(ctx, repo, number)
	p.end()
	return pr, err
}

func TestCheckWaits_ReadsNoReviewsForAWorkItemEndedWhileItsPRWasRead(t *testing.T) {
	t.Parallel()

	// Given G-1 with bob requested on its open PR #5, which ends once GitHub answered the read of PR #5, and bob's
	// approval on GitHub
	gh := &mergeGitHub{pull: mergePull(branch, "open", false)}
	f := mergePRFixture(t, gh)
	requested := requestedOnOpenPR(t, f)
	f.engine.WaitForCleanups()
	f.engine.Pulls = endsAfterPullRead{Pulls: f.engine.Pulls, end: func() { endG1(t, f.store) }}
	gh.setReviews(ghReview("bob", "APPROVED", "abc"))

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then GitHub got no reviews read and G-1's PR keeps bob's request
	if got := reviewsReads(gh); got != 0 {
		t.Errorf("reviews reads = %d, want none; requests %v", got, gh.recorded())
	}
	if diff := cmp.Diff(requested, detail(t, f.store).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}
