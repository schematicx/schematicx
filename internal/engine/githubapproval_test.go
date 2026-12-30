package engine_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// coderabbitLogin is the GitHub login of the outside reviewer coderabbit.
const coderabbitLogin = "coderabbitai[bot]"

// approvalsRequiring is githubRequiring with done requiring approved, coderabbit an outside reviewer, and trust that
// lists alice, the identity login altair-bot and coderabbit's login.
func approvalsRequiring(t *testing.T, f fixture, gh *mergeGitHub, approved ...string) {
	t.Helper()
	githubRequiring(t, f, factory.Requires{Approved: approved}, gh)
	f.engine.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", "altair-bot", coderabbitLogin}).
		WithIdentityLogins("altair-bot")
}

// heldForApprovals is G-1's runs after its agent was held at check for the approvals its done requires.
var heldForApprovals = visit{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "done", Next: "check"}

func assertHeldForApprovals(t *testing.T, f fixture) {
	t.Helper()
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != factory.WaitGitHubApprovals {
		t.Fatalf("G-1 at %s waits for %q, want held at check for %s", d.Item.Station, d.WaitFor,
			factory.WaitGitHubApprovals)
	}
	if diff := cmp.Diff([]visit{heldForApprovals}, visitsOf(t, f, 1)); diff != "" {
		t.Fatalf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_HoldsTheWorkItemWhileAnOutsideReviewersApprovalIsMissingThenGoesOnOnceItApproves(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval, held after its agent finished with no reviews
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	answer := finishDoneOnce(t, f)
	if !strings.Contains(answer.Content[0].Text, "coderabbit has not approved") {
		t.Errorf("answer = %+v, want it to name coderabbit's missing approval", answer)
	}
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)

	// When coderabbit approves, the engine checks the waits and runs G-1's next agent, which finishes with done
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the held run led back to check, and a second agent there left through done
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ARestartedEngineEndsAHoldForAnOutsideReviewersApproval(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check by one engine for coderabbit's approval its done requires, which coderabbit then gave
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))

	// When a new engine on a newly opened store of the same database recovers and checks the waits once
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now, Pulls: f.engine.Pulls,
		Trust: f.engine.Trust, OutsideReviewers: f.engine.OutsideReviewers,
		Remote: f.engine.Remote,
	}
	restartJobs(t, f, restarted, config.DefaultMaxWorking)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	checkWaits(t, restarted)

	// Then G-1 is back at check with a queued run of its agent
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunQueued}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_RunsTheStationsAgentAgainWhenAnOutsideReviewerRequestsChangesDuringTheHold(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)

	// When coderabbit requests changes on the head and the engine checks the waits
	gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "abc"))
	checkWaits(t, f.engine)

	// Then G-1 is back at check with a queued run of its agent
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunQueued}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsTheHoldWhileAnOutsideReviewersChangesAreOnAnOlderCommit(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)

	// When coderabbit's latest review requests changes on an older commit and the engine checks the waits
	gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "old1"))
	checkWaits(t, f.engine)

	// Then G-1 is still held, with no agent queued
	assertHeldForApprovals(t, f)
}

func TestFinish_RefusesAnExitWhileAnOutsideReviewerRequestsChangesOnTheHead(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval, and coderabbit's changes requested on the head
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "abc"))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused naming coderabbit's requested changes, and G-1 stays at check, not held
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "coderabbit requested changes") {
		t.Errorf("answer = %+v, want isError naming coderabbit's requested changes", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_CountsNoOutsideReviewersApprovalGitHubDismissedUntilItApprovesAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval, whose one approval GitHub dismissed
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	gh.setReviews(ghReview(coderabbitLogin, "DISMISSED", "abc"))
	finishDoneOnce(t, f)
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)

	// When coderabbit approves again, the engine checks the waits and runs G-1's next agent, which finishes with done
	gh.setReviews(ghReview(coderabbitLogin, "DISMISSED", "abc"), ghReview(coderabbitLogin, "APPROVED", "abc"))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the second agent left through done
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestFinish_LeavesThroughAnExitRequiringApprovalsOnGitHubOnlyWhenTheRightLoginApproved(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		approved string
		review   map[string]any
		met      bool
	}{
		{"coderabbit approved the head", "coderabbit", ghReview(coderabbitLogin, "APPROVED", "abc"), true},
		{"coderabbit approved an older commit", "coderabbit", ghReview(coderabbitLogin, "APPROVED", "old1"), true},
		{"another login approved for coderabbit", "coderabbit", ghReview("alice", "APPROVED", "abc"), false},
		{"a trusted person approved", "person", ghReview("alice", "APPROVED", "abc"), true},
		{"an identity approved for person", "person", ghReview("altair-bot", "APPROVED", "abc"), false},
		{"the main login approved for person", "person", ghReview("factory-bot", "APPROVED", "abc"), false},
		{"an outside reviewer approved for person", "person", ghReview(coderabbitLogin, "APPROVED", "abc"), false},
		{"an untrusted login approved for person", "person", ghReview("mallory", "APPROVED", "abc"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at check, whose done requires the case's approval, and the case's review on its PR
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsRequiring(t, f, gh, tt.approved)
			gh.setReviews(tt.review)

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then it leaves through done to end when the approval counts, and is otherwise held at check for it
			d := detail(t, f.store)
			leftForEnd := []visit{{Station: "check", Number: 1, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
			if diff := cmp.Diff(leftForEnd, visitsOf(t, f, 1)); tt.met && (answer.IsError || diff != "") {
				t.Errorf("answer = %+v, runs (-want +got):\n%s", answer, diff)
			}
			if !tt.met && (d.Item.Station != "check" || d.WaitFor != factory.WaitGitHubApprovals) {
				t.Errorf("G-1 at %q waiting for %q; want it held at check for %s", d.Item.Station, d.WaitFor,
					factory.WaitGitHubApprovals)
			}
		})
	}
}

func TestCheckWaits_RunsTheStationsAgentOnceMoreAndLetsItLeaveWhenAPersonMergesThePRDuringAnApprovalsHold(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires, on an open PR #5
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)

	// When a person merges PR #5, the engine checks the waits and runs G-1's next agent, which finishes with done,
	// and then checks the waits and runs once more
	gh.setPull(mergePull(branch, "closed", true))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then one more agent ran at check and left through done, and G-1 is not held again
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.WaitFor != "" {
		t.Errorf("G-1 waits for %q, want no hold", d.WaitFor)
	}
}

// pullAtNewHead is G-1's open PR #5 once a commit new was pushed onto it after old.
func pullAtNewHead(state string, merged bool) map[string]any {
	pull := mergePull(branch, state, merged)
	pull["head"] = map[string]any{"sha": "new", "ref": branch}
	return pull
}

// earlierCommitLine is the line saying a person's approval of PR #5 is on an earlier commit than its head new.
const earlierCommitLine = "- a trusted person approved an earlier commit of pull request #5, not its head new: " +
	"the approval is needed again"

func TestFinish_HoldsTheWorkItemWhileAPersonsOnlyApprovalIsOfAnEarlierCommitAndSaysItIsNeededAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires person's approval, and alice's approval of commit old on PR #5 at head new
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "person")
	gh.setPull(pullAtNewHead("open", false))
	gh.setReviews(ghReview("alice", "APPROVED", "old"))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then G-1 is held for the approvals, and the answer and the run's summary say the approval is needed again
	assertHeldForApprovals(t, f)
	summary := runsOfG1(t, f)[0].Finish.Summary
	for _, text := range []string{answer.Content[0].Text, summary} {
		if !strings.Contains(text, earlierCommitLine) || strings.Contains(text, "has not approved") {
			t.Errorf("text = %q, want it to hold %q and no 'has not approved' line", text, earlierCommitLine)
		}
	}
}

func TestFinish_SaysAPersonHasNotApprovedWhenThereIsNoApprovalAtAll(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires person's approval, and no reviews on PR #5 at head new
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "person")
	gh.setPull(pullAtNewHead("open", false))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then the answer says a trusted person has not approved, and nothing of an earlier commit
	text := answer.Content[0].Text
	if !strings.Contains(text, "- a trusted person has not approved pull request #5 on GitHub") ||
		strings.Contains(text, "earlier commit") {
		t.Errorf("answer = %q, want the 'has not approved' line only", text)
	}
}

func TestCheckWaits_KeepsTheHoldWhileAPersonsApprovalIsOfAnEarlierCommitThenEndsItOnceTheyApproveTheHead(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for person's approval its done requires, alice's approval on old and PR #5 at head new
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "person")
	gh.setPull(pullAtNewHead("open", false))
	gh.setReviews(ghReview("alice", "APPROVED", "old"))
	finishDoneOnce(t, f)
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)

	// When alice approves new, the engine checks the waits and runs G-1's next agent, which finishes with done
	gh.setReviews(ghReview("alice", "APPROVED", "old"), ghReview("alice", "APPROVED", "new"))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the held run led back to check, and a second agent there left through done
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_LetsTheWorkItemGoOnWhenAPersonMergesThePRTheyApprovedOnlyAnEarlierCommitOf(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for person's approval its done requires, alice's approval on old and PR #5 at head new
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "person")
	gh.setPull(pullAtNewHead("open", false))
	gh.setReviews(ghReview("alice", "APPROVED", "old"))
	finishDoneOnce(t, f)
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)

	// When a person merges PR #5, the engine checks the waits and runs G-1's next agent, which finishes with done
	gh.setPull(pullAtNewHead("closed", true))
	checkWaits(t, f.engine)
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then a second agent at check left through done, and G-1 is not held again
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunDone, Outcome: "done", Next: factory.End}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if d := detail(t, f.store); d.WaitFor != "" {
		t.Errorf("G-1 waits for %q, want no hold", d.WaitFor)
	}
}

func TestFinish_SaysAPersonsApprovalIsOnAnEarlierCommitWhileAnotherPersonRequestedChangesOnOne(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires person's approval, and on PR #5 at head new alice's approval of old and
	// bob's changes requested on old
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "person")
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", "bob"})
	gh.setPull(pullAtNewHead("open", false))
	gh.setReviews(ghReview("alice", "APPROVED", "old"), ghReview("bob", "CHANGES_REQUESTED", "old"))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then the answer says the approval is on an earlier commit and needed again, that changes requested on an earlier
	// commit stand, and not that nobody approved
	text := answer.Content[0].Text
	changesLine := "- a trusted person requested changes on an earlier commit of pull request #5; a new review is needed"
	if !strings.Contains(text, earlierCommitLine) || !strings.Contains(text, changesLine) ||
		strings.Contains(text, "has not approved") {
		t.Errorf("answer = %q, want it to hold %q and %q, and no 'has not approved' line", text, earlierCommitLine,
			changesLine)
	}
}

func TestFinish_SaysAReviewersChangesOnAnEarlierCommitStandApartFromAMissingApproval(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's and person's approvals, with coderabbit's changes requested
	// on commit old of PR #5 at head new and no person's review
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit", "person")
	gh.setPull(pullAtNewHead("open", false))
	gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "old"))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then the answer says coderabbit's changes on an earlier commit stand, and that a trusted person has not approved
	text := answer.Content[0].Text
	changesLine := "- coderabbit requested changes on an earlier commit of pull request #5; a new review is needed"
	if !strings.Contains(text, changesLine) || strings.Contains(text, "coderabbit has not approved") {
		t.Errorf("answer = %q, want %q and no 'coderabbit has not approved' line", text, changesLine)
	}
	if !strings.Contains(text, "- a trusted person has not approved pull request #5 on GitHub") {
		t.Errorf("answer = %q, want the trusted person's 'has not approved' line", text)
	}
}

// reviewsReads is how many of gh's recorded requests read PR #5's reviews.
func reviewsReads(gh *mergeGitHub) int {
	n := 0
	for _, r := range gh.recorded() {
		if strings.HasPrefix(r, "GET /repos/acme/widgets/pulls/5/reviews?") {
			n++
		}
	}
	return n
}

func TestCheckWaits_ReadsAGitHubApprovalsHoldsReviewsOncePerPass(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires, with no reviews on PR #5
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	before := reviewsReads(gh)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then PR #5's reviews were read once and G-1 is still held for the approvals
	if got := reviewsReads(gh) - before; got != 1 {
		t.Errorf("reviews reads = %d, want 1", got)
	}
	assertHeldForApprovals(t, f)
}

func TestCheckWaits_ReadsNoReviewsForAHeldWorkItemEndedWhileItsPRWasRead(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires, which coderabbit gave, and G-1 ending once
	// GitHub answered the read of PR #5
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
	f.engine.Pulls = endsAfterPullRead{Pulls: f.engine.Pulls, end: func() { endG1(t, f.store) }}
	before := reviewsReads(gh)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then PR #5's reviews were not read and the hold did not end with an approved event
	if got := reviewsReads(gh) - before; got != 0 {
		t.Errorf("reviews reads = %d, want none; requests %v", got, gh.recorded())
	}
	if got := eventsOf(t, f, runsOfG1(t, f)[0].ID); len(got) != 0 {
		t.Errorf("events = %v, want none", got)
	}
}

func TestCheckWaits_EndsAGitHubApprovalsHoldOnTheApprovalWhenThePagesReadOfTheReviewsFails(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval its done requires, which coderabbit gave, and a GitHub whose
	// first read of PR #5's reviews in the pass fails
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsRequiring(t, f, gh, "coderabbit")
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
	gh.failNextReviewReads(1)

	// When the waits are checked
	checkWaits(t, f.engine)

	// Then the hold ended with the approved event and G-1 is back at check with a queued run of its agent
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunQueued}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"approved"}, eventsOf(t, f, runsOfG1(t, f)[0].ID)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
}
