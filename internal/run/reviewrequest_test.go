package run_test

import (
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
)

// asksCodeRabbitAgain is a repo.yaml that holds for a person's approval and asks CodeRabbit again every hour, the
// default, naming its login in another case than GitHub gives it.
const asksCodeRabbitAgain = mergesAfterApproval +
	"review_request:\n  comment: '@coderabbitai review'\n  reviewer: CodeRabbitAI[bot]\n"

const codeRabbitBot = "coderabbitai[bot]"

// testClock is a clock a test sets, read by the runner as its Now.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = at
}

// heldForReview is G-1 held at implement for a person's approval of PR #5 since now, in a repo whose repo.yaml is
// repoYAML, with the runner reading clock.
func heldForReview(t *testing.T, repoYAML string) (fixture, *mergeGitHub, *testClock) {
	t.Helper()
	f, gh := mergeApprovalFixture(t, repoYAML, nil, "")
	clock := &testClock{at: now}
	f.runner.Now = clock.now
	if answer := mergeRunOnce(t, f); answer.Content[0].Text != approvalHold {
		t.Fatalf("merge_pr answered %+v, want the hold for approval", answer)
	}
	return f, gh, clock
}

func checkWaitsAt(t *testing.T, r *run.Runner, clock *testClock, at time.Time) {
	t.Helper()
	clock.set(at)
	checkWaits(t, r)
}

func TestCheckWaits_PostsTheReviewRequestOnceTheIntervalHasPassedSinceTheHoldBegan(t *testing.T) {
	// Given G-1 held for a person's approval since now, in a repo asking CodeRabbit again every hour
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)

	// When the waits are checked a second before the hour is up, then at the hour, then at the hour again
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour-time.Second))
	before := gh.commentsPosted()
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))

	// Then nothing was posted before the hour, and the request was posted verbatim once at it
	if len(before) != 0 {
		t.Errorf("comments before the hour = %q, want none", before)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsTheReviewRequestAgainOnlyAfterAnotherInterval(t *testing.T) {
	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, asked once at the hour
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))

	// When the waits are checked a second before another hour is up, then at it
	checkWaitsAt(t, f.runner, clock, now.Add(2*time.Hour-time.Second))
	before := len(gh.commentsPosted())
	checkWaitsAt(t, f.runner, clock, now.Add(2*time.Hour))

	// Then the second request came only at the second hour
	if before != 1 {
		t.Errorf("comments before the second hour = %d, want 1", before)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review", "@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestOnceTheReviewerGaveAVerdictOnTheHead(t *testing.T) {
	for _, state := range []string{"APPROVED", "CHANGES_REQUESTED"} {
		t.Run(state, func(t *testing.T) {
			// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and CodeRabbit's review of head abc
			f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
			gh.setReviews(ghReview(codeRabbitBot, "COMMENTED", "old1"), ghReview(codeRabbitBot, state, "abc"))

			// When the waits are checked once the hour is up
			checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))

			// Then no request is posted
			if got := gh.commentsPosted(); len(got) != 0 {
				t.Errorf("comments = %q, want none", got)
			}
		})
	}
}

func TestCheckWaits_PostsTheReviewRequestWhenTheReviewersVerdictIsOnAnOlderCommit(t *testing.T) {
	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and CodeRabbit's approval of an older commit
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	gh.setReviews(ghReview(codeRabbitBot, "APPROVED", "old1"))

	// When the waits are checked once the hour is up
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))

	// Then the request is posted
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenRepoYAMLNamesNone(t *testing.T) {
	// Given G-1 held since now in a repo whose repo.yaml names no review_request
	f, gh, clock := heldForReview(t, mergesAfterApproval)

	// When the waits are checked once a day is up
	checkWaitsAt(t, f.runner, clock, now.Add(24*time.Hour))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenRepoYAMLIsMissing(t *testing.T) {
	// Given G-1 held since now, after which the repo's default branch lost its repo.yaml
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	gh.mu.Lock()
	delete(gh.files, "main")
	gh.mu.Unlock()

	// When the waits are checked once a day is up
	checkWaitsAt(t, f.runner, clock, now.Add(24*time.Hour))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

// restartedOnNewStore is a new runner on a newly opened store of f's database, as a restart makes, reading clock.
func restartedOnNewStore(t *testing.T, f fixture, clock *testClock) *run.Runner {
	t.Helper()
	s, err := store.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	r := &run.Runner{
		Store: s, Definition: f.runner.Definition, Repos: f.runner.Repos, Home: f.runner.Home,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: clock.now, Pulls: f.runner.Pulls,
		Trust: f.runner.Trust, MayMerge: f.runner.MayMerge,
	}
	if err := r.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return r
}

func TestCheckWaits_ARestartedRunnerPostsNoReviewRequestBeforeTheIntervalSinceTheHoldBegan(t *testing.T) {
	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and the server restarted
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted runner checks the waits a second before the hour is up
	checkWaitsAt(t, restarted, clock, now.Add(time.Hour-time.Second))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_ARestartedRunnerDoesNotPostAReviewRequestAgainBeforeTheIntervalSinceTheRecordedOne(t *testing.T) {
	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, asked at the hour, then a restart
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.runner, clock, now.Add(time.Hour))
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted runner checks the waits a second before another hour is up
	checkWaitsAt(t, restarted, clock, now.Add(2*time.Hour-time.Second))

	// Then only the request from before the restart was posted
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}
