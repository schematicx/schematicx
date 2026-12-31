package engine_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/jira/jiratest"
)

// onePullGitHub answers reads of PR #5 with pull, the next failures of them with a 502, and counts them.
type onePullGitHub struct {
	mu       sync.Mutex
	pull     map[string]any
	failures int
	reads    int
}

func (g *onePullGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.URL.Path != "/repos/acme/widgets/pulls/5" {
		http.NotFound(w, r)
		return
	}
	g.reads++
	if g.failures > 0 {
		g.failures--
		http.Error(w, `{"message":"Bad Gateway"}`, http.StatusBadGateway)
		return
	}
	_ = json.NewEncoder(w).Encode(g.pull)
}

func (g *onePullGitHub) set(pull map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pull = pull
}

func (g *onePullGitHub) readCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reads
}

// mirrorFixture is a fixture whose clock moves only with passAfter.
type mirrorFixture struct {
	fixture
	t       *testing.T
	clock   *testClock
	tracker jiraTracker
}

// passAfter runs a pass once the clock is d later, and then sends the pending writes.
func (f mirrorFixture) passAfter(d time.Duration) {
	f.t.Helper()
	f.clock.set(f.clock.now().Add(d))
	f.engine.MirrorPullRequestsOnTickets(f.t.Context())
	sendJiraWrites(f.t, f.fixture, f.tracker)
}

// mirroredPRFixture is a G-1 from ABC-12 at stations' first with PR #5, read from gh.
func mirroredPRFixture(t *testing.T, api *jiratest.API, gh *onePullGitHub, stations ...factory.Station) mirrorFixture {
	t.Helper()
	f := mirrorFixture{
		fixture: jiraTicketFixture(t, api, &bytes.Buffer{}, stations...), t: t, clock: &testClock{at: time.Now()},
		tracker: jira.NewTracker(api, jiraSite),
	}
	f.engine.Now = f.clock.now
	f.engine.TicketComments = true
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	setPR(t, f.fixture, 5)
	return f
}

// endedJiraFixture is a G-1 from ABC-12 with PR #5, read from gh, that ended from a, the only station of its factory,
// which is no merge station.
func endedJiraFixture(t *testing.T, api *jiratest.API, gh *onePullGitHub) mirrorFixture {
	t.Helper()
	f := mirroredPRFixture(t, api, gh, station("a", to(factory.End)))
	scriptedClaude(t, f.engine, "finish_ok")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	assertDoneAtEnd(t, f.fixture)
	sendJiraWrites(t, f.fixture, f.tracker)
	return f
}

func TestRunOnce_SetsAJiraTicketDoneAtEndWithoutAMergeStation(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 whose PR #5 is merged, in a factory without a merge station
	api := &jiratest.API{}

	// When G-1 ends
	endedJiraFixture(t, api, &onePullGitHub{pull: ghPull(5, "closed", true)})

	// Then ABC-12 is done
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
}

func TestMirrorPullRequestsOnTickets_SetsATicketDoneOnceAPersonMergesThePRAfterTheEnd(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 that ended with its PR #5 open, and a pass that left ABC-12 in progress
	api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "open", false)}
	f := endedJiraFixture(t, api, gh)
	f.passAfter(0)
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Fatalf("ABC-12 in category %q before the merge, want indeterminate", got)
	}

	// When a person merges PR #5 and two more passes run, five minutes apart
	gh.set(ghPull(5, "closed", true))
	f.passAfter(5 * time.Minute)
	reads := gh.readCount()
	f.passAfter(5 * time.Minute)

	// Then ABC-12 is done, and PR #5 is no longer read
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
	if got := gh.readCount(); got != reads {
		t.Errorf("PR #5 was read %d more times once ABC-12 was done, want none", got-reads)
	}
}

func TestMirrorPullRequestsOnTickets_SetsATicketDoneAfterTheReadAtTheEndFailed(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 that ended with its PR #5 merged while GitHub answered the read of it with a 502
	api := &jiratest.API{}
	f := endedJiraFixture(t, api, &onePullGitHub{pull: ghPull(5, "closed", true), failures: 1})
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Fatalf("ABC-12 in category %q after the failed read, want indeterminate", got)
	}

	// When the next pass runs
	f.passAfter(0)

	// Then ABC-12 is done
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
}

func TestMirrorPullRequestsOnTickets_SetsATicketDoneOnceAClosedPRIsReopenedAndMerged(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 that ended with its PR #5 closed without a merge, as a pass read
	api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", false)}
	f := endedJiraFixture(t, api, gh)
	f.passAfter(0)
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Fatalf("ABC-12 in category %q while PR #5 is closed, want indeterminate", got)
	}

	// When a person reopens and merges PR #5 and a pass runs an hour later
	gh.set(ghPull(5, "closed", true))
	f.passAfter(time.Hour)

	// Then ABC-12 is done
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
}

func TestMirrorPullRequestsOnTickets_SetsATicketDoneWhileItsWorkItemIsStillAtALaterStation(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 waiting at verify, not ended, with its PR #5 merged
	api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", true)}
	f := mirroredPRFixture(t, api, gh, station("verify", to(factory.End)))

	// When a pass runs
	f.passAfter(0)

	// Then ABC-12 is done
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
}

func TestMirrorPullRequestsOnTickets_MovesATicketThroughInProgressToDoneInAStepwiseWorkflow(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		// writes is how many ticket writes G-1 has before the pass.
		writes int
	}{
		{"admitted just before a restart", 1},
		{"admitted by a version that kept no writes", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 at verify with its PR #5 merged and ABC-12 still to do, in a Jira offering done only from in progress
			api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", true)}
			f := mirroredPRFixture(t, api, gh, station("verify", to(factory.End)))
			f.tracker = jira.NewTracker(&jiratest.Stepwise{API: api}, jiraSite)
			if c.writes == 0 {
				deleteTicketWrites(t, f.fixture)
			}
			if got := len(pendingJira(t, f.fixture)); got != c.writes {
				t.Fatalf("%d pending writes before the pass, want %d", got, c.writes)
			}

			// When a pass runs
			f.passAfter(0)

			// Then ABC-12 went in progress and then done
			if diff := cmp.Diff([]string{"ABC-12 21", "ABC-12 31"}, api.Posted()); diff != "" {
				t.Errorf("transition POSTs (-want +got):\n%s", diff)
			}
		})
	}
}

func deleteTicketWrites(t *testing.T, f fixture) {
	t.Helper()
	db, err := sql.Open("sqlite", rawDSN(f.dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), "DELETE FROM ticket_writes"); err != nil {
		t.Fatal(err)
	}
}

func TestMirrorPullRequestsOnTickets_ReadsAnUnmergedPRAgainOnlyAfterItsInterval(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		gh       *onePullGitHub
		interval time.Duration
	}{
		{"open", &onePullGitHub{pull: ghPull(5, "open", false)}, 5 * time.Minute},
		{"unreadable", &onePullGitHub{failures: 1000}, 5 * time.Minute},
		{"closed", &onePullGitHub{pull: ghPull(5, "closed", false)}, time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 from ABC-12 whose PR #5 a pass found not merged
			f := mirroredPRFixture(t, &jiratest.API{}, c.gh, station("a", to(factory.End)))
			f.passAfter(0)
			first := c.gh.readCount()

			// When one pass runs a minute before the interval is over and one at its end
			f.passAfter(c.interval - time.Minute)
			early := c.gh.readCount() - first
			f.passAfter(time.Minute)
			due := c.gh.readCount() - first - early

			// Then only the second read PR #5
			if first == 0 || early != 0 || due == 0 {
				t.Errorf("reads of PR #5: %d at first, %d early, %d when due; want some, none, some", first, early, due)
			}
		})
	}
}

func TestMirrorPullRequestsOnTickets_CommentsAPRStoredJustBeforeARestartOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12, not ended, whose PR was stored without its comment, as at a stop right after storing it
	api := &jiratest.API{}
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("a", to(factory.End)))
	f.engine.TicketComments = true
	setPR(t, f, 12)

	// When two passes run, each before a round that sends the pending writes
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	sendJiraWrites(t, f, jira.NewTracker(api, jiraSite))

	// Then ABC-12 has one comment, linking to the PR
	var got []string
	for _, c := range api.CommentsOn("ABC-12") {
		got = append(got, jira.Markdown(c.Body))
	}
	want := []string{"Pull request: [acme/widgets#12](https://github.com/acme/widgets/pull/12)"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}

// inProgressUnkept is a store that can keep no in progress write.
type inProgressUnkept struct{ engine.Store }

func (s inProgressUnkept) AddTicketStateWrite(ctx context.Context, letter string, number int, state factory.State,
	at time.Time,
) (factory.TicketWrite, error) {
	if state == factory.InProgress {
		return factory.TicketWrite{}, errors.New("disk full")
	}
	return s.Store.AddTicketStateWrite(ctx, letter, number, state, at)
}

func TestMirrorPullRequestsOnTickets_KeepsNoDoneWhileItsInProgressCannotBeKept(t *testing.T) {
	t.Parallel()

	// Given G-1 with its PR #5 merged and no writes, in a Jira offering done only from in progress, and a pass during
	// which the store could keep no in progress write
	api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", true)}
	f := mirroredPRFixture(t, api, gh, station("verify", to(factory.End)))
	f.tracker = jira.NewTracker(&jiratest.Stepwise{API: api}, jiraSite)
	deleteTicketWrites(t, f.fixture)
	store := f.engine.Store
	f.engine.Store = inProgressUnkept{store}
	f.passAfter(0)
	f.engine.Store = store

	// When the next pass runs
	f.passAfter(time.Minute)

	// Then ABC-12 went in progress and then done
	if diff := cmp.Diff([]string{"ABC-12 21", "ABC-12 31"}, api.Posted()); diff != "" {
		t.Errorf("transition POSTs (-want +got):\n%s", diff)
	}
}
