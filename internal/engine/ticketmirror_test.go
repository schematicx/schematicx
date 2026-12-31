package engine_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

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

// endedJiraFixture is a G-1 from ABC-12 with PR #5, read from gh, that ended from a, the only station of its factory,
// which is no merge station.
func endedJiraFixture(t *testing.T, api *jiratest.API, gh *onePullGitHub) fixture {
	t.Helper()
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("a", to(factory.End)))
	f.engine.TicketComments = jira.NewTracker(api, jiraSite)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}
	setPR(t, f, 5)
	scriptedClaude(t, f.engine, "finish_ok")
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	assertDoneAtEnd(t, f)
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
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Fatalf("ABC-12 in category %q before the merge, want indeterminate", got)
	}

	// When a person merges PR #5 and two more passes run
	gh.set(ghPull(5, "closed", true))
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	reads := gh.readCount()
	f.engine.MirrorPullRequestsOnTickets(t.Context())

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
	f.engine.MirrorPullRequestsOnTickets(t.Context())

	// Then ABC-12 is done
	if got := api.Category("ABC-12"); got != "done" {
		t.Errorf("ABC-12 in category %q, want done", got)
	}
}

func TestMirrorPullRequestsOnTickets_StopsReadingAPRClosedWithoutAMerge(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12 that ended with its PR #5 closed without a merge
	api, gh := &jiratest.API{}, &onePullGitHub{pull: ghPull(5, "closed", false)}
	f := endedJiraFixture(t, api, gh)

	// When two passes run
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	reads := gh.readCount()
	f.engine.MirrorPullRequestsOnTickets(t.Context())

	// Then the second did not read PR #5, and ABC-12 is still in progress
	if got := gh.readCount(); got != reads {
		t.Errorf("PR #5 was read %d more times once closed, want none", got-reads)
	}
	if got := api.Category("ABC-12"); got != "indeterminate" {
		t.Errorf("ABC-12 in category %q, want indeterminate", got)
	}
}

func TestMirrorPullRequestsOnTickets_CommentsAPRStoredJustBeforeARestartOnce(t *testing.T) {
	t.Parallel()

	// Given G-1 from ABC-12, not ended, whose PR was stored without its comment, as at a stop right after storing it
	api := &jiratest.API{}
	f := jiraTicketFixture(t, api, &bytes.Buffer{}, station("a", to(factory.End)))
	f.engine.TicketComments = jira.NewTracker(api, jiraSite)
	setPR(t, f, 12)

	// When two passes run
	f.engine.MirrorPullRequestsOnTickets(t.Context())
	f.engine.MirrorPullRequestsOnTickets(t.Context())

	// Then ABC-12 has one comment, linking to the PR
	comments, err := api.Comments(t.Context(), "ABC-12")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range comments {
		got = append(got, jira.Markdown(c.Body))
	}
	want := []string{"Pull request: [acme/widgets#12](https://github.com/acme/widgets/pull/12)"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("comments (-want +got):\n%s", diff)
	}
}
