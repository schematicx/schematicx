package engine_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/repoyaml"
	"github.com/schematicx/schematicx/internal/sqlite"
)

// asksCodeRabbitAgain is a repo.yaml that holds for a person's approval and asks CodeRabbit again every hour, the
// default, naming its login in another case than GitHub gives it.
const asksCodeRabbitAgain = mergesAfterApproval +
	"review_request:\n  comment: '@coderabbitai review'\n  reviewer: CodeRabbitAI[bot]\n"

const codeRabbitBot = "coderabbitai[bot]"

// testClock is a clock a test sets, read by the engine as its Now.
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
// repoYAML, with the engine reading clock.
func heldForReview(t *testing.T, repoYAML string) (fixture, *mergeGitHub, *testClock) {
	t.Helper()
	f, gh := mergeApprovalFixture(t, repoYAML, nil, "")
	clock := &testClock{at: now}
	f.engine.Now = clock.now
	if answer := mergeRunOnce(t, f); answer.Content[0].Text != approvalHold {
		t.Fatalf("merge_pr answered %+v, want the hold for approval", answer)
	}
	return f, gh, clock
}

func checkWaitsAt(t *testing.T, r *engine.Engine, clock *testClock, at time.Time) {
	t.Helper()
	clock.set(at)
	checkWaits(t, r)
}

func TestCheckWaits_PostsTheReviewRequestOnceTheIntervalHasPassedSinceTheHoldBegan(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a person's approval since now, in a repo asking CodeRabbit again every hour
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)

	// When the waits are checked a second before the hour is up, then at the hour, then at the hour again
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour-time.Second))
	before := gh.commentsPosted()
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then nothing was posted before the hour, and the request was posted verbatim once at it
	if len(before) != 0 {
		t.Errorf("comments before the hour = %q, want none", before)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ReadsNoReviewsForAReviewRequestOfAHeldWorkItemEndedWhileItsPRWasRead(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a person's approval since now, in a repo asking CodeRabbit again every hour, and G-1 ending
	// once GitHub answered the first read of PR #5
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	var once sync.Once
	f.engine.Pulls = endsAfterPullRead{Pulls: f.engine.Pulls, end: func() { once.Do(func() { endG1(t, f.store) }) }}
	before := reviewsReads(gh)

	// When the waits are checked at the hour
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then PR #5's reviews were not read and no review request was posted
	if got := reviewsReads(gh) - before; got != 0 {
		t.Errorf("reviews reads = %d, want none; requests %v", got, gh.recorded())
	}
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_PostsTheReviewRequestAgainOnlyAfterAnotherInterval(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, asked once at the hour
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// When the waits are checked a second before another hour is up, then at it
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour-time.Second))
	before := len(gh.commentsPosted())
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))

	// Then the second request came only at the second hour
	if before != 1 {
		t.Errorf("comments before the second hour = %d, want 1", before)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review", "@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

// asksCodeRabbitTwice is asksCodeRabbitAgain with two tries.
const asksCodeRabbitTwice = asksCodeRabbitAgain + "  tries: 2\n"

func TestCheckWaits_PostsNoReviewRequestOnceTheHoldGotItsTries(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries
	f, gh, clock := heldForReview(t, asksCodeRabbitTwice)

	// When the waits are checked at the first, second and third hour
	for hour := 1; hour <= 3; hour++ {
		checkWaitsAt(t, f.engine, clock, now.Add(time.Duration(hour)*time.Hour))
	}

	// Then exactly two requests were posted
	if diff := cmp.Diff([]string{"@coderabbitai review", "@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

// heldRunID is the held run of G-1's only hold.
func heldRunID(t *testing.T, f fixture) int64 {
	t.Helper()
	waits, err := f.store.ListGitHubWaits(t.Context())
	if err != nil || len(waits) != 1 {
		t.Fatalf("waits = %+v, %v; want one", waits, err)
	}
	return waits[0].RunID
}

func TestCheckWaits_AsksAgainOnALaterHoldOfTheSameRunOnlyAnIntervalAfterItBegan(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries, both posted, then its wait
	// settled at two and a half hours into another station held for a person's approval
	f, gh, clock := heldForReview(t, asksCodeRabbitTwice)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	moved := now.Add(2*time.Hour + 30*time.Minute)
	event, err := factory.NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventApproved, PR: 5, At: moved.Format(time.RFC3339)},
		moved)
	if err != nil {
		t.Fatal(err)
	}
	to := factory.Arrival{Station: "implement", Wait: factory.WaitStation{WaitFor: factory.WaitPersonApproval, Next: "end"}}
	if _, _, _, err := f.store.SettleWait(t.Context(), heldRunID(t, f), event, to, moved); err != nil {
		t.Fatalf("settle: %v", err)
	}

	// When the waits are checked a second before an hour after the move, then at it
	checkWaitsAt(t, f.engine, clock, moved.Add(time.Hour-time.Second))
	before := len(gh.commentsPosted())
	checkWaitsAt(t, f.engine, clock, moved.Add(time.Hour))

	// Then the later hold got its first request only an hour after it began
	if before != 2 {
		t.Errorf("comments before the hour after the move = %d, want 2", before)
	}
	if got := len(gh.commentsPosted()); got != 3 {
		t.Errorf("comments = %d, want 3", got)
	}
}

func TestCheckWaits_RecordsTheVerdictOnTheHeadOnceTheHoldGotItsTries(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries, both posted, and then
	// CodeRabbit's approval of head abc
	f, gh, clock := heldForReview(t, asksCodeRabbitTwice)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	gh.setReviews(ghReview(codeRabbitBot, "APPROVED", "abc"))

	// When the waits are checked another hour later
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))

	// Then the hold is recorded as reviewed, so its reviewer is not silent
	runID := heldRunID(t, f)
	askings, err := f.store.ReviewAskings(t.Context(), []int64{runID})
	if err != nil {
		t.Fatal(err)
	}
	if got := askings[runID]; !got.Reviewed || got.SilentReviewer(now.Add(3*time.Hour)) != "" {
		t.Errorf("asking = %+v, want it reviewed", got)
	}
}

func TestCheckWaits_LeavesTheReviewerSilentWithoutAVerdictOnTheHead(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries, both posted, and CodeRabbit's
	// approval of an older commit
	f, gh, clock := heldForReview(t, asksCodeRabbitTwice)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	gh.setReviews(ghReview(codeRabbitBot, "APPROVED", "old1"))

	// When the waits are checked another hour later
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))

	// Then CodeRabbit, as repo.yaml names it, is silent on the hold
	runID := heldRunID(t, f)
	askings, err := f.store.ReviewAskings(t.Context(), []int64{runID})
	if err != nil {
		t.Fatal(err)
	}
	if got := askings[runID].SilentReviewer(now.Add(3 * time.Hour)); got != "CodeRabbitAI[bot]" {
		t.Errorf("silent reviewer = %q, want CodeRabbitAI[bot]", got)
	}
}

func TestCheckWaits_MakesTheReviewerSilentAgainOnANewHeadAfterAVerdictOnTheOldOne(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries, both posted, CodeRabbit's
	// approval of head abc seen, and then a push of head def
	f, gh, clock := heldForReview(t, asksCodeRabbitTwice)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	gh.setReviews(ghReview(codeRabbitBot, "APPROVED", "abc"))
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))
	pull := mergePull(branch, "open", false)
	pull["head"] = map[string]any{"sha": "def", "ref": branch}
	gh.setPull(pull)

	// When the waits are checked another hour later
	checkWaitsAt(t, f.engine, clock, now.Add(4*time.Hour))

	// Then CodeRabbit is silent on the hold again, and no request is posted past the two tries
	runID := heldRunID(t, f)
	askings, err := f.store.ReviewAskings(t.Context(), []int64{runID})
	if err != nil {
		t.Fatal(err)
	}
	if got := askings[runID].SilentReviewer(now.Add(4 * time.Hour)); got != "CodeRabbitAI[bot]" {
		t.Errorf("silent reviewer = %q, want CodeRabbitAI[bot]", got)
	}
	if got := len(gh.commentsPosted()); got != 2 {
		t.Errorf("%d comments posted, want 2", got)
	}
}

func (g *mergeGitHub) setRepoYAML(content string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files["main"] = content
}

func TestCheckWaits_MakesTheReviewerSilentOnceTriesAreLoweredToTheRequestsPosted(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, six tries, posted at the first and second
	// hour, and then repo.yaml lowered to two tries
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	gh.setRepoYAML(asksCodeRabbitTwice)

	// When the waits are checked another hour later
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))

	// Then no third request is posted and CodeRabbit is silent on the hold
	if got := len(gh.commentsPosted()); got != 2 {
		t.Errorf("%d comments posted, want 2", got)
	}
	runID := heldRunID(t, f)
	askings, err := f.store.ReviewAskings(t.Context(), []int64{runID})
	if err != nil {
		t.Fatal(err)
	}
	if got := askings[runID].SilentReviewer(now.Add(3 * time.Hour)); got != "CodeRabbitAI[bot]" {
		t.Errorf("silent reviewer = %q, want CodeRabbitAI[bot]", got)
	}
}

func TestCheckWaits_AsksAgainOnAnApprovedHoldWhoseWayOnIsAtItsMaxVisits(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now at implement for a person's approval, leading to review, which has reached its
	// max_visits, in a repo asking CodeRabbit again every hour, and alice's approval of head abc
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	for i, st := range f.engine.Definition.Current().Factories[0].Stations {
		if st.Name == "review" {
			f.engine.Definition.Current().Factories[0].Stations[i].MaxVisits = 1
		}
	}
	event, err := factory.NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventApproved, PR: 5, At: now.Format(time.RFC3339)},
		now)
	if err != nil {
		t.Fatal(err)
	}
	to := factory.Arrival{Station: "implement", Wait: factory.WaitStation{WaitFor: factory.WaitPersonApproval, Next: "review"}}
	if _, _, _, err := f.store.SettleWait(t.Context(), heldRunID(t, f), event, to, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))

	// When the waits are checked an hour later
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then G-1 is still held at implement and CodeRabbit was asked again
	if d := detail(t, f.store); d.Item.Station != "implement" || d.WaitFor != factory.WaitPersonApproval {
		t.Errorf("G-1 at %q waiting for %q, want implement waiting for person_approval", d.Item.Station, d.WaitFor)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestOnceTheReviewerGaveAVerdictOnTheHead(t *testing.T) {
	t.Parallel()

	for _, state := range []string{"APPROVED", "CHANGES_REQUESTED"} {
		t.Run(state, func(t *testing.T) {
			// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and CodeRabbit's review of head abc
			f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
			gh.setReviews(ghReview(codeRabbitBot, "COMMENTED", "old1"), ghReview(codeRabbitBot, state, "abc"))

			// When the waits are checked once the hour is up
			checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

			// Then no request is posted
			if got := gh.commentsPosted(); len(got) != 0 {
				t.Errorf("comments = %q, want none", got)
			}
		})
	}
}

func TestCheckWaits_PostsTheReviewRequestWhenTheReviewersVerdictIsOnAnOlderCommit(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and CodeRabbit's approval of an older commit
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	gh.setReviews(ghReview(codeRabbitBot, "APPROVED", "old1"))

	// When the waits are checked once the hour is up
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then the request is posted
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenRepoYAMLNamesNone(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now in a repo whose repo.yaml names no review_request
	f, gh, clock := heldForReview(t, mergesAfterApproval)

	// When the waits are checked once a day is up
	checkWaitsAt(t, f.engine, clock, now.Add(24*time.Hour))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenRepoYAMLIsMissing(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, after which the repo's default branch lost its repo.yaml
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	gh.mu.Lock()
	delete(gh.files, "main")
	gh.mu.Unlock()

	// When the waits are checked once a day is up
	checkWaitsAt(t, f.engine, clock, now.Add(24*time.Hour))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

// restartedOnNewStore is a new engine on a newly opened store of f's database, as a restart makes, reading clock.
func restartedOnNewStore(t *testing.T, f fixture, clock *testClock) *engine.Engine {
	t.Helper()
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	r := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: clock.now, Pulls: f.engine.Pulls,
		Trust: f.engine.Trust, MayMerge: f.engine.MayMerge,
		Remote: f.engine.Remote,
	}
	restartJobs(t, f, r, config.DefaultMaxWorking)
	if err := r.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return r
}

func TestCheckWaits_ARestartedEnginePostsNoReviewRequestBeforeTheIntervalSinceTheHoldBegan(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and the server restarted
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted engine checks the waits a second before the hour is up
	checkWaitsAt(t, restarted, clock, now.Add(time.Hour-time.Second))

	// Then no comment is posted
	if got := gh.commentsPosted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_ARestartedEngineDoesNotPostAReviewRequestAgainBeforeTheIntervalSinceTheRecordedOne(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, asked at the hour, then a restart
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted engine checks the waits a second before another hour is up
	checkWaitsAt(t, restarted, clock, now.Add(2*time.Hour-time.Second))

	// Then only the request from before the restart was posted
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ARestartedEngineDoesNotPostAReviewRequestAgainAFractionOfASecondBeforeTheInterval(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, asked at 900ms past the hour, then a
	// restart
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour+900*time.Millisecond))
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted engine checks the waits at 100ms past the next hour, 800ms short of the interval
	checkWaitsAt(t, restarted, clock, now.Add(2*time.Hour+100*time.Millisecond))

	// Then only the request from before the restart was posted
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

// reviewPulls is GitHub for review requests: every repo's default branch main has asksCodeRabbitAgain, every PR is
// open at head abc with no reviews unless prs has it, and the comments posted are kept as "repo#pr". onPullRequest, when
// set, is called on each PR read.
type reviewPulls struct {
	engine.Pulls
	mu            sync.Mutex
	comments      []string
	prs           map[int]github.PullRequest
	onPullRequest func()
}

func (p *reviewPulls) DefaultBranch(context.Context, string) (string, error) { return "main", nil }

func (p *reviewPulls) FileAt(_ context.Context, _, path, _ string) (string, bool, error) {
	return asksCodeRabbitAgain, path == repoyaml.Path, nil
}

func (p *reviewPulls) PullRequest(_ context.Context, _ string, number int) (github.PullRequest, error) {
	if p.onPullRequest != nil {
		p.onPullRequest()
	}
	if pr, ok := p.prs[number]; ok {
		return pr, nil
	}
	return github.PullRequest{Number: number, State: "open", HeadSHA: "abc"}, nil
}

func (p *reviewPulls) Reviews(context.Context, string, int) ([]github.Review, error) { return nil, nil }

func (p *reviewPulls) CreateComment(_ context.Context, repo string, number int, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.comments = append(p.comments, fmt.Sprintf("%s#%d", repo, number))
	return nil
}

func (p *reviewPulls) posted() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.comments...)
}

// heldItem is a work item to hold for a person's approval: its repo, its PR and when its hold began.
type heldItem struct {
	repo   string
	pr     int
	heldAt time.Time
}

// heldInRepos is an engine reading clock, set at now, over a store holding a work item for a person's approval
// per item, G-1 for the first and G-2, G-3… for the next, with GitHub as reviewPulls. It returns the held runs' ids
// in order.
func heldInRepos(t *testing.T, items ...heldItem) (fixture, *reviewPulls, *testClock, []int64) {
	t.Helper()
	first := items[0]
	f := newFixtureForItem(t, "", factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: first.repo,
		Ticket: github.Ticket(first.repo, github.Issue{
			Number: 1, Author: "octocat", CreatedAt: now.Add(-time.Hour),
		}, factory.InProgress),
		Title:   "Item 1",
		Station: "implement", CreatedAt: now.Add(-time.Hour),
	}, nil)
	pulls := &reviewPulls{}
	clock := &testClock{at: now}
	f.engine.Pulls, f.engine.Now, f.engine.Trust = pulls, clock.now, nil
	runIDs := make([]int64, len(items))
	for i, item := range items {
		number := 1
		if i > 0 {
			var err error
			number, err = f.store.InsertWorkItem(t.Context(), factory.WorkItem{
				Factory: "gizmo", Letter: "G", Repo: item.repo,
				Ticket: github.Ticket(item.repo, github.Issue{
					Number: i + 1, Author: "octocat", CreatedAt: now.Add(-time.Hour),
				}, factory.InProgress),
				Title:   fmt.Sprintf("Item %d", i+1),
				Station: "implement", CreatedAt: now.Add(-time.Hour),
			})
			if err != nil {
				t.Fatalf("insert work item %d: %v", i+1, err)
			}
		}
		runIDs[i] = holdForApproval(t, f, number, item)
	}
	return f, pulls, clock, runIDs
}

// holdForApproval sets G-number's PR to item's and holds it at implement for a person's approval from item.heldAt.
func holdForApproval(t *testing.T, f fixture, number int, item heldItem) int64 {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "UPDATE work_items SET pr_number = ?, pr_url = ? WHERE number = ?",
		item.pr, fmt.Sprintf("https://github.com/%s/pull/%d", item.repo, item.pr), number); err != nil {
		t.Fatal(err)
	}
	start, err := factory.NewEntry(factory.KindIssue, factory.IssueData{Title: "Item"}, item.heldAt.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	runID, _, err := f.store.StartRun(t.Context(), "G", number, item.heldAt.Add(-time.Minute), start)
	if err != nil {
		t.Fatalf("start run of G-%d: %v", number, err)
	}
	done, err := factory.NewEntry(factory.KindDone, map[string]string{}, item.heldAt)
	if err != nil {
		t.Fatal(err)
	}
	finish := factory.Finish{Summary: "Opened the PR.", Short: "opened the pr", Next: factory.End}
	if _, _, err := f.store.FinishRunAndHold(t.Context(), runID, done, finish, factory.WaitPersonApproval,
		item.heldAt); err != nil {
		t.Fatalf("hold G-%d: %v", number, err)
	}
	return runID
}

func TestCheckWaits_PostsTheRequestsOfOneRepoOneIntervalApartOldestHoldFirst(t *testing.T) {
	t.Parallel()

	// Given G-1 held since 10 minutes after now and G-2 since now, in one repo asking CodeRabbit again every hour
	f, pulls, clock, _ := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now.Add(10 * time.Minute)},
		heldItem{repo: "acme/widgets", pr: 6, heldAt: now},
	)

	// When the waits are checked at two hours, a second before three, and at three
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	first := pulls.posted()
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour-time.Second))
	before := pulls.posted()
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))

	// Then the older hold G-2 was asked for first, alone, and G-1 only an hour later
	if diff := cmp.Diff([]string{"acme/widgets#6"}, first); diff != "" {
		t.Errorf("comments of the first pass (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(first, before); diff != "" {
		t.Errorf("comments before the hour since the first (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"acme/widgets#6", "acme/widgets#5"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestOnAPRThatConflictsWithItsBase(t *testing.T) {
	t.Parallel()

	// Given G-1 held for a person's approval since now with its exit past the station, so a conflict does not end the
	// hold, in a repo asking CodeRabbit again every hour, its PR #5 not mergeable
	f, pulls, clock, runIDs := heldInRepos(t, heldItem{repo: "acme/widgets", pr: 5, heldAt: now})
	conflicting := false
	pulls.prs = map[int]github.PullRequest{
		5: {Number: 5, State: "open", HeadSHA: "abc", Mergeable: &conflicting, MergeableState: "dirty"},
	}

	// When the waits are checked once the hour has passed
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then no comment was posted and no request recorded
	if got := pulls.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
	askings, err := f.store.ReviewAskings(t.Context(), runIDs)
	if err != nil {
		t.Fatal(err)
	}
	if len(askings) != 0 {
		t.Errorf("review askings = %+v, want none", askings)
	}
}

func TestCheckWaits_GivesThePassesRequestToTheNextHoldWhenTheOlderOnesPRConflicts(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now and G-2 since 10 minutes after, in one repo asking CodeRabbit again every hour, G-1's
	// PR #5 conflicting with its base
	f, pulls, clock, _ := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now},
		heldItem{repo: "acme/widgets", pr: 6, heldAt: now.Add(10 * time.Minute)},
	)
	conflicting := false
	pulls.prs = map[int]github.PullRequest{5: {Number: 5, State: "open", HeadSHA: "abc", Mergeable: &conflicting}}

	// When the waits are checked once at two hours
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))

	// Then the request was posted on G-2's PR
	if diff := cmp.Diff([]string{"acme/widgets#6"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsTheReviewRequestOnAPROfUnknownMergeability(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now in a repo asking CodeRabbit again every hour, GitHub not yet knowing whether PR #5 merges
	f, pulls, clock, _ := heldInRepos(t, heldItem{repo: "acme/widgets", pr: 5, heldAt: now})
	pulls.prs = map[int]github.PullRequest{5: {Number: 5, State: "open", HeadSHA: "abc", MergeableState: "unknown"}}

	// When the waits are checked once the hour has passed
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then the request was posted on its PR
	if diff := cmp.Diff([]string{"acme/widgets#5"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_BreaksATieInHoldTimeByTheWorkItem(t *testing.T) {
	t.Parallel()

	// Given G-1 and G-2 held since now in one repo asking CodeRabbit again every hour
	f, pulls, clock, _ := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now},
		heldItem{repo: "acme/widgets", pr: 6, heldAt: now},
	)

	// When the waits are checked at the hour
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then only G-1 is asked for
	if diff := cmp.Diff([]string{"acme/widgets#5"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsTheRequestsOfTwoReposInOnePass(t *testing.T) {
	t.Parallel()

	// Given G-1 held in acme/widgets and G-2 in acme/gadgets, both since now, each repo asking again every hour
	f, pulls, clock, _ := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now},
		heldItem{repo: "acme/gadgets", pr: 6, heldAt: now},
	)

	// When the waits are checked at the hour
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))

	// Then both are asked for
	if diff := cmp.Diff([]string{"acme/gadgets#6", "acme/widgets#5"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ARequestOnAnEndedHoldStillDelaysTheNextRequestInTheRepo(t *testing.T) {
	t.Parallel()

	// Given G-1 and G-2 held since now in one repo asking again every hour, G-1 asked for at the hour, then its hold ended
	f, pulls, clock, runIDs := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now},
		heldItem{repo: "acme/widgets", pr: 6, heldAt: now.Add(time.Minute)},
	)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	settled, err := factory.NewEntry(factory.KindEvent, factory.EventData{
		Event: factory.EventApproved, PR: 5,
		At: now.Add(90 * time.Minute).Format(time.RFC3339),
	}, now.Add(90*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.store.SettleWait(t.Context(), runIDs[0], settled, factory.Arrival{Station: factory.End},
		now.Add(90*time.Minute)); err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// When the waits are checked a second before two hours, then at two hours
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour-time.Second))
	before := pulls.posted()
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))

	// Then G-2 was asked for only an hour after G-1's request
	if diff := cmp.Diff([]string{"acme/widgets#5"}, before); diff != "" {
		t.Errorf("comments before two hours (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"acme/widgets#5", "acme/widgets#6"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_ARestartedEngineKeepsTheRepoSpacing(t *testing.T) {
	t.Parallel()

	// Given G-1 and G-2 held since now in one repo asking again every hour, G-1 asked for at the hour, then a restart
	f, pulls, clock, _ := heldInRepos(t,
		heldItem{repo: "acme/widgets", pr: 5, heldAt: now},
		heldItem{repo: "acme/widgets", pr: 6, heldAt: now.Add(time.Minute)},
	)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	restarted := restartedOnNewStore(t, f, clock)

	// When the restarted engine checks the waits a second before two hours
	checkWaitsAt(t, restarted, clock, now.Add(2*time.Hour-time.Second))

	// Then only G-1's request from before the restart was posted
	if diff := cmp.Diff([]string{"acme/widgets#5"}, pulls.posted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

// listChanges is the work items of the events waiting on ch, read without blocking.
func listChanges(ch <-chan engine.Event) []string {
	var refs []string
	for {
		select {
		case e := <-ch:
			refs = append(refs, e.WorkItem)
		default:
			return refs
		}
	}
}

func TestCheckWaits_TellsTheListWhenAnIntervalHasPassedSinceTheLastTry(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, two tries, both posted, a pass half an
	// hour after the second, and a subscriber to the list
	f, _, clock := heldForReview(t, asksCodeRabbitTwice)
	checkWaitsAt(t, f.engine, clock, now.Add(time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour+30*time.Minute))
	f.engine.Events = &engine.Events{}
	ch, unsubscribe := f.engine.Events.SubscribeAll()
	defer unsubscribe()

	// When the waits are checked an hour after the second try
	checkWaitsAt(t, f.engine, clock, now.Add(3*time.Hour))

	// Then the list is told that G-1 changed, as it now waits for a person
	if diff := cmp.Diff([]string{"G-1"}, listChanges(ch)); diff != "" {
		t.Errorf("list changes (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhilePausedAndPostsTheOneDueAfterResume(t *testing.T) {
	t.Parallel()

	// Given G-1 held since now, in a repo asking CodeRabbit again every hour, and the factory paused
	f, gh, clock := heldForReview(t, asksCodeRabbitAgain)
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatal(err)
	}

	// When the waits are checked at two hours while paused, then the factory resumes and they are checked again
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))
	whilePaused := gh.commentsPosted()
	if _, err := f.engine.Resume(t.Context(), now.Add(2*time.Hour), "ops", "updated"); err != nil {
		t.Fatal(err)
	}
	checkWaitsAt(t, f.engine, clock, now.Add(2*time.Hour))

	// Then nothing was posted during the pause, and the request that came due was posted once after resume
	if len(whilePaused) != 0 {
		t.Errorf("comments while paused = %q, want none", whilePaused)
	}
	if diff := cmp.Diff([]string{"@coderabbitai review"}, gh.commentsPosted()); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenThePauseComesDuringThePass(t *testing.T) {
	t.Parallel()

	// Given G-1 held for approval since now, in a repo asking CodeRabbit again every hour, its request due
	f, pulls, clock, _ := heldInRepos(t, heldItem{repo: "acme/widgets", pr: 5, heldAt: now})
	clock.set(now.Add(2 * time.Hour))

	// When the factory is paused while the pass reads the held PR
	pulls.onPullRequest = func() {
		pulls.onPullRequest = nil
		if err := f.engine.Pause(t.Context(), now.Add(2*time.Hour), "ops", "updating"); err != nil {
			t.Error(err)
		}
	}
	checkWaits(t, f.engine)

	// Then no request was posted
	if got := pulls.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}

func TestCheckWaits_PostsNoReviewRequestWhenThePauseComesWhileTheRequestReadsThePR(t *testing.T) {
	t.Parallel()

	// Given G-1 held for approval since now, in a repo asking CodeRabbit again every hour, its request due
	f, pulls, clock, _ := heldInRepos(t, heldItem{repo: "acme/widgets", pr: 5, heldAt: now})
	clock.set(now.Add(2 * time.Hour))

	// When the factory is paused on the second PR read, the one the review request makes after the pause check
	reads := 0
	pulls.onPullRequest = func() {
		reads++
		if reads != 2 {
			return
		}
		if err := f.engine.Pause(t.Context(), now.Add(2*time.Hour), "ops", "updating"); err != nil {
			t.Error(err)
		}
	}
	checkWaits(t, f.engine)

	// Then no request was posted
	if got := pulls.posted(); len(got) != 0 {
		t.Errorf("comments = %q, want none", got)
	}
}
