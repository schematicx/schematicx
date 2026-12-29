package engine_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// approvalsAndThreadsRequiring is approvalsRequiring for coderabbit's approval with done also requiring answered
// threads.
func approvalsAndThreadsRequiring(t *testing.T, f fixture, gh *mergeGitHub, threadsAnswered bool) {
	t.Helper()
	githubRequiring(t, f, factory.Requires{Approved: []string{"coderabbit"}, ThreadsAnswered: threadsAnswered}, gh)
	f.engine.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.engine.Trust = github.NewTrust("factory-bot", []string{"alice", "altair-bot", coderabbitLogin}).
		WithIdentityLogins("altair-bot")
}

func setThreadsDown(gh *mergeGitHub, down bool) {
	gh.mu.Lock()
	defer gh.mu.Unlock()
	gh.threadsDown = down
}

var coderabbitThread = threadsAnswer(false, ghComment(coderabbitLogin, "Handle the error here."))

func TestCheckWaits_EndsAHoldForAnOutsideReviewersApprovalOnItsOpenThreadWhenTheExitRequiresAnsweredThreads(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, its done also requiring answered threads, and coderabbit then
	// posting a COMMENTED review with an open thread
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsAndThreadsRequiring(t, f, gh, true)
	finishDoneOnce(t, f)
	assertHeldForApprovals(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "COMMENTED", "abc"))
	gh.setThreads(coderabbitThread)

	// When the engine checks the waits, and G-1's next agent finishes with done
	checkWaits(t, f.engine)
	afterHold := visitsOf(t, f, 1)
	event := heldAtCheckEvent(t, f)["event"]
	answer := finishDoneOnce(t, f)

	// Then the hold ended with threads_open into a queued run at check, whose finish is refused naming the thread
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunQueued}}
	if diff := cmp.Diff(want, afterHold); diff != "" {
		t.Errorf("runs after the hold (-want +got):\n%s", diff)
	}
	if event != factory.EventThreadsOpen {
		t.Errorf("held run's event = %v, want %q", event, factory.EventThreadsOpen)
	}
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "made.txt:1 by "+coderabbitLogin) {
		t.Errorf("answer = %+v, want isError naming made.txt:1 by %s", answer, coderabbitLogin)
	}
}

func TestCheckWaits_KeepsAHoldForAnOutsideReviewersApprovalWhenNoThreadIsLeftToAnswer(t *testing.T) {
	t.Parallel()

	marker, err := github.CommentMarker("reply", "G-1")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"a thread last commented by the factory": threadsAnswer(false,
			ghComment(coderabbitLogin, "Handle the error here."), ghComment("factory-bot", "Handled.\n"+marker)),
		"a thread last commented by an untrusted login": threadsAnswer(false,
			ghComment(coderabbitLogin, "Handle the error here."), ghComment("mallory", "Agreed.")),
		"a resolved thread": threadsAnswer(true, ghComment(coderabbitLogin, "Handle the error here.")),
	}
	for name, threads := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 held at check for coderabbit's approval, its done also requiring answered threads, and the
			// case's thread
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			approvalsAndThreadsRequiring(t, f, gh, true)
			finishDoneOnce(t, f)
			gh.setReviews(ghReview(coderabbitLogin, "COMMENTED", "abc"))
			gh.setThreads(threads)

			// When the engine checks the waits
			checkWaits(t, f.engine)

			// Then G-1 is still held, with no agent queued
			assertHeldForApprovals(t, f)
		})
	}
}

func TestCheckWaits_KeepsAHoldForAnOutsideReviewersApprovalOnAnOpenThreadWhenTheExitDoesNotRequireAnsweredThreads(
	t *testing.T,
) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, its done not requiring answered threads, and coderabbit's
	// open thread
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsAndThreadsRequiring(t, f, gh, false)
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "COMMENTED", "abc"))
	gh.setThreads(coderabbitThread)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then G-1 is still held, with no agent queued
	assertHeldForApprovals(t, f)
}

func TestCheckWaits_KeepsAnApprovedHoldWhileTheThreadsCannotBeReadThenEndsItApproved(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, its done also requiring answered threads, coderabbit's
	// approval of the head in, and GitHub failing the threads read
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsAndThreadsRequiring(t, f, gh, true)
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))
	setThreadsDown(gh, true)

	// When the engine checks the waits, then again once the threads read succeeds with no open thread
	checkWaits(t, f.engine)
	assertHeldForApprovals(t, f)
	setThreadsDown(gh, false)
	checkWaits(t, f.engine)

	// Then the second check ended the hold with approved into a queued run at check
	want := []visit{heldForApprovals, {Station: "check", Number: 2, Status: factory.RunQueued}}
	if diff := cmp.Diff(want, visitsOf(t, f, 1)); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if event := heldAtCheckEvent(t, f)["event"]; event != factory.EventApproved {
		t.Errorf("held run's event = %v, want %q", event, factory.EventApproved)
	}
}

func TestCheckWaits_EndsAHoldForAnOutsideReviewersApprovalWithRequestedChangesBeforeAnOpenThread(t *testing.T) {
	t.Parallel()

	// Given G-1 held at check for coderabbit's approval, its done also requiring answered threads, and coderabbit then
	// requesting changes on the head with an open thread
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	approvalsAndThreadsRequiring(t, f, gh, true)
	finishDoneOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "CHANGES_REQUESTED", "abc"))
	gh.setThreads(coderabbitThread)

	// When the engine checks the waits
	checkWaits(t, f.engine)

	// Then the hold ended with changes_requested
	if event := heldAtCheckEvent(t, f)["event"]; event != factory.EventChangesRequested {
		t.Errorf("held run's event = %v, want %q", event, factory.EventChangesRequested)
	}
}
