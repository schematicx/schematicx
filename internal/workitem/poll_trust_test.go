package workitem_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

func firstSet(logins ...string) string {
	for _, l := range logins {
		if l != "" {
			return l
		}
	}
	return ""
}

func TestPollOnce_AdmitsAnIssueWhoseLabelsWereBothAddedByTheTokensLogin(t *testing.T) {
	// Given acme/widgets#7 whose factory:g and ready were added by the token's login
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": botLogin, "ready": botLogin},
	}}}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_SkipsAnIssueWhoseTriggerLabelAStrangerAddedAndLogsItOnce(t *testing.T) {
	// Given acme/widgets#7 whose ready label was added by mallory
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"ready": "mallory"},
	}}}})

	// When polling twice
	for range 2 {
		if err := f.poller.PollOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Then it is not admitted, and one log line names the issue, the label and mallory
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
	lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines = %q, want one", lines)
	}
	for _, want := range []string{"repo=acme/widgets", "issue=7", "label=ready", "login=mallory"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("log line %q does not hold %s", lines[0], want)
		}
	}
}

func TestPollOnce_SkipsAnIssueWhoseFactoryLabelAStrangerAdded(t *testing.T) {
	// Given acme/widgets#7 whose factory:g label was added by mallory
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "mallory"},
	}}}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is not admitted
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
}

func TestPollOnce_AdmitsAnIssueLabelledByTheTokensLoginInAnotherCase(t *testing.T) {
	// Given viewer answering Bot-User, and acme/widgets#7 whose labels events say bot-user added
	f := newPoller(t, &fakeGitHub{login: "Bot-User", repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "bot-user", "ready": "bot-user"},
	}}}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_KeepsAnAdmittedItemWithoutRereadingItsLabelEvents(t *testing.T) {
	// Given acme/widgets#7 admitted by one poll, whose label events then name mallory
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.setAddedBy("acme/widgets", 7, map[string]string{"factory:g": "mallory", "ready": "mallory"})
	before := len(fake.requestedPaths())

	// When polling again
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then the item stays and its events were not asked for
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("stored issues (-want +got):\n%s", diff)
	}
	for _, path := range fake.requestedPaths()[before:] {
		if strings.HasSuffix(path, "/events") {
			t.Errorf("requested %s, want no events request", path)
		}
	}
}

func TestPollOnce_SkipsEveryIssueWhenTheTokensLoginIsUnknown(t *testing.T) {
	// Given a poller with no trust, and acme/widgets#7 labelled by the token's login
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})
	f.poller.Trust = nil

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is not admitted
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
}

func TestPollOnce_AdmitsASkippedIssueOnceATrustedLoginReaddsItsTriggerLabel(t *testing.T) {
	// Given trusted logins Alice, and acme/widgets#7 skipped by one poll because mallory added ready
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"ready": "mallory"},
	}}}}
	f := newPoller(t, fake)
	f.poller.Trust = github.NewTrust(botLogin, []string{"Alice"})
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.issues(t); len(got) != 0 {
		t.Fatalf("admitted issues after mallory's label = %v, want none", got)
	}

	// When the events show ready re-added by alice and polling again
	fake.setAddedBy("acme/widgets", 7, map[string]string{"ready": "alice"})
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_TrustsOnlyTheListedLoginsWhileTheTokensLoginIsUnknown(t *testing.T) {
	// Given an unknown token login, trusted logins alice, #7 labelled by alice and #8 labelled by the token's login
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {
		{number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "alice", "ready": "alice"}},
		{number: 8, labels: []string{"factory:g", "ready"}},
	}}})
	f.poller.Trust = github.NewTrust("", []string{"alice"})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then only #7 is admitted
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_SkipsALabelByTheTokensWouldBeLoginWhenTheLoginCannotBeLearned(t *testing.T) {
	// Given #7 labelled by factory-bot, the token's would-be login, which is not listed, and a GitHub refusing
	// /graphql, so the token's login is unknown
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(refusing.Close)
	client := &github.Client{BaseURL: refusing.URL, HTTP: refusing.Client(), Tokens: staticToken("t")}
	f.poller.Tracker = github.IssueTracker{Client: client}
	f.poller.Trust = github.NewTokenTrust(t.Context(), client, []string{"alice"})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then #7 is not admitted
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
}

func TestPollOnce_AFailedEventsReadStoresTheProblem(t *testing.T) {
	// Given GitHub listing acme/widgets#7 labelled for g but answering 503 for its events
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	events := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(events.Close)
	f.useClient(&github.Client{BaseURL: events.URL, HTTP: events.Client(), Tokens: staticToken("t")})

	// When polling once
	err := f.poller.PollOnce(t.Context())

	// Then the poll fails, nothing is admitted and the problem names the status
	if err == nil {
		t.Error("PollOnce error = nil, want the 503")
	}
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
	want := &workitem.GitHubProblem{
		Tool: "github.com", Fix: "wait for GitHub to answer again; it answered 503 Service Unavailable",
	}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
}

func (f *fakeGitHub) setLabels(repo string, number int, labels []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issues := slices.Clone(f.repos[repo])
	for i := range issues {
		if issues[i].number == number {
			issues[i].labels = labels
		}
	}
	f.repos[repo] = issues
}

func TestPollOnce_LogsASkippedIssueAgainWhenItsLabelSetChangesFromAbToAAndB(t *testing.T) {
	// Given acme/widgets#7 labelled "a,b" besides factory:g and ready, whose ready mallory added, skipped by one poll
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{
		number: 7, labels: []string{"a,b", "factory:g", "ready"}, addedBy: map[string]string{"ready": "mallory"},
	}}}}
	f := newPoller(t, fake)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When its "a,b" label is replaced by a and b and polling twice more
	fake.setLabels("acme/widgets", 7, []string{"a", "b", "factory:g", "ready"})
	for range 2 {
		if err := f.poller.PollOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Then the skip was logged twice: once per label set
	if got := strings.Count(f.logs.String(), "login=mallory"); got != 2 {
		t.Errorf("skip log lines = %d in %q, want 2", got, f.logs.String())
	}
}

func TestPollOnce_AdmitsNoIssueWhoseStartingLabelAnIdentityAddedEvenWhenItsLoginIsListed(t *testing.T) {
	// Given trusted logins alice and reviewer-bot, reviewer-bot also an identity's login, #7's ready added by
	// reviewer-bot and #8's ready added by alice
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {
		{number: 7, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "alice", "ready": "reviewer-bot"}},
		{number: 8, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "alice", "ready": "alice"}},
	}}})
	f.poller.Trust = github.NewTrust(botLogin, []string{"alice", "reviewer-bot"}).WithIdentityLogins("Reviewer-Bot")

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then only #8, labelled by the person, is admitted
	if diff := cmp.Diff([]int{8}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

// downThenUpViewer answers GraphQL's viewer 503 while down is set, and reviewer-bot after.
type downThenUpViewer struct{ down atomic.Bool }

func (v *downThenUpViewer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	if v.down.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"reviewer-bot"}}}`))
}

func TestPollOnce_AdmitsAPersonsIssueOnTheNextPassOnceAnIdentitysLoginReadsAgainAfterA503(t *testing.T) {
	// Given #8 labelled by trusted alice, and an identity whose login GitHub answers 503 for in the first pass only
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {
		{number: 8, labels: []string{"factory:g", "ready"}, addedBy: map[string]string{"factory:g": "alice", "ready": "alice"}},
	}}})
	viewer := &downThenUpViewer{}
	viewer.down.Store(true)
	server := httptest.NewServer(viewer)
	t.Cleanup(server.Close)
	identity := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t2")}
	f.poller.Trust = github.NewTrust(botLogin, []string{"alice"}).WithIdentities(identity)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	admittedWhileDown := f.issues(t)

	// When GitHub answers the identity's login again and polling once more
	viewer.down.Store(false)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then #8 waited while the login was unknown and is admitted on the second pass
	if len(admittedWhileDown) != 0 {
		t.Errorf("admitted while the login was unknown = %v, want none", admittedWhileDown)
	}
	if diff := cmp.Diff([]int{8}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}
