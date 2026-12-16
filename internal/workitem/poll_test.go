package workitem_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/workitem"
)

var (
	issueCreated = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	pollTime     = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
)

type staticToken string

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }

type fakeIssue struct {
	number      int
	labels      []string
	pullRequest bool
	// addedBy names who added a label; a label not in it was added by the token's login.
	addedBy map[string]string
}

const botLogin = "factory-bot"

// fakeGitHub serves the issues list of each repo, filtered by the labels query like GitHub, perPage issues a page,
// each issue's label events, and /user with login (botLogin when empty).
type fakeGitHub struct {
	mu      sync.Mutex
	repos   map[string][]fakeIssue
	perPage int
	login   string
	methods []string
	paths   []string
	// status, when not zero, is the status every request is answered with instead of the issues.
	status int
	// cutOff makes every answer a 200 whose body breaks off in the middle of the array.
	cutOff bool
	// stall, when not nil, makes every answer a 200 that sends part of the array and then blocks until stall closes.
	stall chan struct{}
	// requests, when not nil, gets each request's method, dropped when the channel is full.
	requests chan string
}

func (f *fakeGitHub) cutOffBodies(cut bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutOff = cut
}

func (f *fakeGitHub) stallBodies(stall chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stall = stall
}

func (f *fakeGitHub) answerWith(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.methods = append(f.methods, r.Method)
	f.paths = append(f.paths, r.URL.Path)
	status, cutOff, stall, repos := f.status, f.cutOff, f.stall, f.repos
	f.mu.Unlock()
	if f.requests != nil && strings.HasSuffix(r.URL.Path, "/issues") {
		select {
		case f.requests <- r.Method:
		default:
		}
	}
	if status != 0 {
		http.Error(w, `{"message":"Bad credentials"}`, status)
		return
	}
	if stall != nil {
		_, _ = w.Write([]byte(`[{"number": 7, "title": "Iss`))
		w.(http.Flusher).Flush()
		select {
		case <-stall:
		case <-r.Context().Done():
		}
		return
	}
	if cutOff {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte(`[{"number": 7, "title": "Iss`))
		return
	}
	if r.URL.Path == "/user" {
		_ = json.NewEncoder(w).Encode(map[string]any{"login": firstSet(f.login, botLogin)})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/events") {
		f.serveEvents(w, r, repos)
		return
	}
	repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/issues")
	label := r.URL.Query().Get("labels")
	var matching []map[string]any
	for _, is := range repos[repo] {
		if !slices.Contains(is.labels, label) {
			continue
		}
		labels := make([]map[string]any, 0, len(is.labels))
		for _, l := range is.labels {
			labels = append(labels, map[string]any{"name": l})
		}
		item := map[string]any{
			"number": is.number, "title": "Issue " + strconv.Itoa(is.number), "body": "Body", "created_at": issueCreated,
			"user": map[string]any{"login": "octo"}, "labels": labels,
		}
		if is.pullRequest {
			item["pull_request"] = map[string]any{}
		}
		matching = append(matching, item)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if f.perPage > 0 {
		start := min(page*f.perPage, len(matching))
		end := min(start+f.perPage, len(matching))
		if end < len(matching) {
			q := r.URL.Query()
			q.Set("page", strconv.Itoa(page+1))
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+"?"+q.Encode()+`>; rel="next"`)
		}
		matching = matching[start:end]
	}
	if matching == nil {
		matching = []map[string]any{}
	}
	_ = json.NewEncoder(w).Encode(matching)
}

// serveEvents answers /repos/{owner}/{repo}/issues/{n}/events with a labeled event per label of the issue, each by its
// addedBy login or the token's login, after an unlabeled one by the token's login.
func (f *fakeGitHub) serveEvents(w http.ResponseWriter, r *http.Request, repos map[string][]fakeIssue) {
	rest := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/events")
	repo, number, _ := strings.Cut(rest, "/issues/")
	events := []map[string]any{}
	for _, is := range repos[repo] {
		if strconv.Itoa(is.number) != number {
			continue
		}
		for _, l := range is.labels {
			events = append(events,
				map[string]any{
					"event": "unlabeled", "label": map[string]any{"name": l}, "actor": map[string]any{"login": botLogin},
					"created_at": issueCreated,
				},
				map[string]any{
					"event": "labeled", "label": map[string]any{"name": l},
					"actor": map[string]any{"login": firstSet(is.addedBy[l], f.login, botLogin)}, "created_at": issueCreated,
				})
		}
	}
	_ = json.NewEncoder(w).Encode(events)
}

func (f *fakeGitHub) setAddedBy(repo string, number int, addedBy map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issues := slices.Clone(f.repos[repo])
	for i := range issues {
		if issues[i].number == number {
			issues[i].addedBy = addedBy
		}
	}
	f.repos[repo] = issues
}

func (f *fakeGitHub) requestedPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.paths)
}

type pollFixture struct {
	poller *workitem.Poller
	store  *store.Store
	logs   *bytes.Buffer
	github *fakeGitHub
	server *httptest.Server
}

// useTokens makes the poller read the fake GitHub with tokens.
func (f pollFixture) useTokens(tokens github.TokenSource) {
	f.useClient(&github.Client{BaseURL: f.server.URL, HTTP: f.server.Client(), Tokens: tokens})
}

// useClient makes the poller read GitHub with client, trusting the login it reads, as start does; a failed read
// leaves the login unknown.
func (f pollFixture) useClient(client *github.Client) {
	login, _ := client.Login(context.Background())
	f.poller.Issues = client
	f.poller.Trust = github.NewTrust(login, nil)
}

// newPoller returns a poller over acme/widgets and factory g with stations build (label ready) and fix (label bug).
func newPoller(t *testing.T, fake *fakeGitHub) pollFixture {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var logs bytes.Buffer
	def := definition.Definition{Factories: []definition.Factory{{
		Key: "g", Letter: "G",
		Stations: []definition.Station{
			{Name: "build", StartsOn: definition.StartsOn{Label: "ready"}},
			{Name: "fix", StartsOn: definition.StartsOn{Label: "bug"}},
			{Name: "review"},
		},
	}}}
	p := &workitem.Poller{
		Store:      s,
		Definition: def,
		Repos:      []string{"acme/widgets"},
		Logger:     slog.New(slog.NewTextHandler(&logs, nil)),
		Now:        func() time.Time { return pollTime },
	}
	f := pollFixture{poller: p, store: s, logs: &logs, github: fake, server: server}
	f.useTokens(staticToken("t"))
	return f
}

func (f pollFixture) issues(t *testing.T) []int {
	t.Helper()
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var numbers []int
	for _, w := range items {
		numbers = append(numbers, w.Issue)
	}
	return numbers
}

func TestPollOnce_AdmitsALabelledIssueAtItsStartingStation(t *testing.T) {
	// Given acme/widgets#7 labelled factory:g and ready
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then one work item holds the issue, factory g and station build, created at the poll time
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []workitem.WorkItem{{
		Factory: "g", Letter: "G", Number: 1, Repo: "acme/widgets", Issue: 7, Title: "Issue 7", Body: "Body", Author: "octo",
		IssueCreatedAt: issueCreated, Station: "build", CreatedAt: pollTime,
	}}
	if diff := cmp.Diff(want, items); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestPollOnce_ASecondPollAddsNothing(t *testing.T) {
	// Given a labelled issue already admitted by one poll
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When polling again
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then there is still one work item
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AdmitsOneIssueOnceUnderTwoSpellingsOfItsRepo(t *testing.T) {
	// Given issue #7 labelled factory:g and ready, listed under acme/widgets and Acme/Widgets
	issue := []fakeIssue{{number: 7, labels: []string{"factory:g", "ready"}}}
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": issue, "Acme/Widgets": issue}})
	f.poller.Repos = []string{"acme/widgets", "Acme/Widgets"}

	// When polling once
	err := f.poller.PollOnce(t.Context())
	admitted := f.issues(t)

	// Then the poll succeeds and one work item holds the issue
	if err != nil {
		t.Errorf("PollOnce = %v, want nil", err)
	}
	if diff := cmp.Diff([]int{7}, admitted); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_LeavesOutIssuesThatAreNotPlainlyInOneFactoryAndStation(t *testing.T) {
	cases := []struct {
		name  string
		issue fakeIssue
		logs  int
	}{
		{name: "starting label without factory label", issue: fakeIssue{number: 1, labels: []string{"ready"}}},
		{name: "factory label without starting label", issue: fakeIssue{number: 2, labels: []string{"factory:g"}}},
		{
			name:  "pull request",
			issue: fakeIssue{number: 3, labels: []string{"factory:g", "ready"}, pullRequest: true},
		},
		{
			name:  "two factory labels",
			issue: fakeIssue{number: 4, labels: []string{"factory:g", "factory:h", "ready"}},
			logs:  1,
		},
		{
			name:  "two starting stations' labels",
			issue: fakeIssue{number: 5, labels: []string{"factory:g", "ready", "bug"}},
			logs:  1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given the issue in acme/widgets
			f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {tc.issue}}})

			// When polling once
			if err := f.poller.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			// Then it is not admitted, and the log holds the expected lines naming the repo and the issue
			if got := f.issues(t); len(got) != 0 {
				t.Errorf("admitted issues = %v, want none", got)
			}
			lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
			if f.logs.Len() == 0 {
				lines = nil
			}
			if len(lines) != tc.logs {
				t.Fatalf("log lines = %q, want %d", lines, tc.logs)
			}
			for _, l := range lines {
				if !strings.Contains(l, "repo=acme/widgets") || !strings.Contains(l, "issue="+strconv.Itoa(tc.issue.number)) {
					t.Errorf("log line %q does not name acme/widgets and issue %d", l, tc.issue.number)
				}
			}
		})
	}
}

func TestPollOnce_LogsAnIssueInTwoDefinedFactoriesOnce(t *testing.T) {
	// Given factories g and h both starting on ready, and an issue labelled for both
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{
		"acme/widgets": {{number: 4, labels: []string{"factory:g", "factory:h", "ready"}}},
	}})
	f.poller.Definition.Factories = append(f.poller.Definition.Factories, definition.Factory{
		Key: "h", Letter: "H", Stations: []definition.Station{{Name: "start", StartsOn: definition.StartsOn{Label: "ready"}}},
	})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is not admitted and one line is logged
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
	if n := strings.Count(f.logs.String(), "\n"); n != 1 {
		t.Errorf("log = %q, want one line", f.logs.String())
	}
}

func TestPollOnce_SkipsAnIssueInTwoFactoriesWhenOneFactoryLabelIsAlsoATrigger(t *testing.T) {
	// Given an issue selecting g and h, where factory:h also starts k
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{
		"acme/widgets": {{number: 4, labels: []string{"factory:g", "factory:h", "ready"}}},
	}})
	f.poller.Definition.Factories = append(f.poller.Definition.Factories,
		definition.Factory{
			Key: "h", Letter: "H", Stations: []definition.Station{{Name: "start", StartsOn: definition.StartsOn{Label: "ready"}}},
		},
		definition.Factory{
			Key: "k", Letter: "K", Stations: []definition.Station{{Name: "start", StartsOn: definition.StartsOn{Label: "factory:h"}}},
		},
	)

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is not admitted and one line is logged
	if got := f.issues(t); len(got) != 0 {
		t.Errorf("admitted issues = %v, want none", got)
	}
	if n := strings.Count(f.logs.String(), "\n"); n != 1 {
		t.Errorf("log = %q, want one line", f.logs.String())
	}
}

func TestPollOnce_AdmitsALabelledIssueInARepoOutsideTheStationsScheduleRepos(t *testing.T) {
	// Given station build whose schedule runs on acme/other only, and an issue in acme/widgets labelled for it
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}})
	f.poller.Definition.Factories[0].Stations[0].StartsOn.Repos = []string{"acme/other"}

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AdmitsAnIssueWhoseStartingLabelBeginsWithFactory(t *testing.T) {
	// Given station build starting on factory:ready, as in the docs, and an issue labelled factory:g and factory:ready
	f := newPoller(t, &fakeGitHub{repos: map[string][]fakeIssue{
		"acme/widgets": {{number: 7, labels: []string{"factory:g", "factory:ready"}}},
	}})
	f.poller.Definition.Factories[0].Stations[0].StartsOn.Label = "factory:ready"

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then it is admitted and nothing is logged
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
	if f.logs.Len() != 0 {
		t.Errorf("log = %q, want nothing", f.logs.String())
	}
}

func TestPollOnce_AdmitsIssuesSpreadOverTwoPages(t *testing.T) {
	// Given three labelled issues served two a page
	labels := []string{"factory:g", "ready"}
	f := newPoller(t, &fakeGitHub{perPage: 2, repos: map[string][]fakeIssue{
		"acme/widgets": {{number: 1, labels: labels}, {number: 2, labels: labels}, {number: 3, labels: labels}},
	}})

	// When polling once
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then all three are admitted
	got := f.issues(t)
	if diff := cmp.Diff([]int{1, 2, 3}, slices.Sorted(slices.Values(got))); diff != "" {
		t.Errorf("admitted issues (-want +got):\n%s", diff)
	}
}

func TestPollOnce_SendsOnlyGETRequests(t *testing.T) {
	// Given a labelled issue
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)

	// When polling twice
	for range 2 {
		if err := f.poller.PollOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Then GitHub saw only GETs
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, m := range fake.methods {
		if m != http.MethodGet {
			t.Errorf("methods = %v, want only GET", fake.methods)
			break
		}
	}
}

func TestRun_PollsUntilTheContextIsDone(t *testing.T) {
	// Given a poller with a short interval and a labelled issue
	fake := &fakeGitHub{
		repos:    map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}},
		requests: make(chan string, 16),
	}
	f := newPoller(t, fake)
	f.poller.Interval = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	// When running it until GitHub has been polled twice, then cancelling
	go func() {
		f.poller.Run(ctx)
		close(done)
	}()
	for i := range 2 {
		select {
		case <-fake.requests:
		case <-time.After(10 * time.Second):
			t.Fatalf("GitHub was polled %d times, want 2", i)
		}
	}
	cancel()

	// Then Run returns
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the context was done")
	}
}

func noEnv(string) (string, bool) { return "", false }

func failingGH(context.Context) ([]byte, error) { return nil, errors.New("not logged in") }

func ghPrinting(token string) func(context.Context) ([]byte, error) {
	return func(context.Context) ([]byte, error) { return []byte(token + "\n"), nil }
}

func TestPollOnce_A401AfterAnAdmittingPollKeepsTheItemAndStoresTheProblem(t *testing.T) {
	cases := []struct {
		name   string
		tokens github.TokenSource
		want   workitem.GitHubProblem
	}{
		{
			name:   "token from gh",
			tokens: github.EnvOrGH{LookupEnv: noEnv, GHToken: ghPrinting("from-gh")},
			want:   workitem.GitHubProblem{Tool: "gh", Fix: "gh auth login"},
		},
		{
			name: "token from GITHUB_TOKEN",
			tokens: github.EnvOrGH{
				LookupEnv: func(string) (string, bool) { return "from-env", true }, GHToken: ghPrinting("from-gh"),
			},
			want: workitem.GitHubProblem{Tool: "GITHUB_TOKEN", Fix: "set GITHUB_TOKEN to a valid token"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a poll that admitted acme/widgets#7, then GitHub answering 401
			fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
			f := newPoller(t, fake)
			f.useTokens(tc.tokens)
			if err := f.poller.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}
			fake.answerWith(http.StatusUnauthorized)

			// When polling again
			err := f.poller.PollOnce(t.Context())

			// Then the poll fails, the item is still stored and the problem names the tool and fix
			if err == nil {
				t.Fatal("PollOnce error = nil, want the 401")
			}
			if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
				t.Errorf("stored issues (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(&tc.want, f.poller.Problem()); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPollOnce_NoTokenStoresSignInWithGH(t *testing.T) {
	// Given no GITHUB_TOKEN and a failing gh
	f := newPoller(t, &fakeGitHub{})
	f.useTokens(github.EnvOrGH{LookupEnv: noEnv, GHToken: failingGH})

	// When polling once
	_ = f.poller.PollOnce(t.Context())

	// Then the problem is gh, fixed by gh auth login
	want := &workitem.GitHubProblem{Tool: "gh", Fix: "gh auth login"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AnUnreachableGitHubStoresCheckTheNetwork(t *testing.T) {
	// Given a fake GitHub that has been closed
	f := newPoller(t, &fakeGitHub{})
	f.server.Close()

	// When polling once
	_ = f.poller.PollOnce(t.Context())

	// Then the problem is github.com, fixed by checking the network
	want := &workitem.GitHubProblem{Tool: "github.com", Fix: "check this machine's network connection"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
}

func TestPollOnce_ABodyCutOffAfterAnAdmittingPollKeepsTheItemAndStoresCheckTheNetwork(t *testing.T) {
	// Given a poll that admitted acme/widgets#7, then GitHub answering 200 with a body that breaks off
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.cutOffBodies(true)

	// When polling again
	_ = f.poller.PollOnce(t.Context())

	// Then the item is still stored and the problem is github.com, fixed by checking the network
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("stored issues (-want +got):\n%s", diff)
	}
	want := &workitem.GitHubProblem{Tool: "github.com", Fix: "check this machine's network connection"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
}

func TestPollOnce_ARefusalAfterAnAdmittingPollKeepsTheItemAndStoresWaitForGitHub(t *testing.T) {
	cases := []struct {
		name   string
		status int
		fix    string
	}{
		{name: "403", status: http.StatusForbidden, fix: "wait for GitHub to answer again; it answered 403 Forbidden"},
		{
			name: "503", status: http.StatusServiceUnavailable,
			fix: "wait for GitHub to answer again; it answered 503 Service Unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a poll that admitted acme/widgets#7, then GitHub answering the status
			fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
			f := newPoller(t, fake)
			if err := f.poller.PollOnce(t.Context()); err != nil {
				t.Fatal(err)
			}
			fake.answerWith(tc.status)

			// When polling again
			_ = f.poller.PollOnce(t.Context())

			// Then the item is still stored and the problem is github.com, naming the status
			if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
				t.Errorf("stored issues (-want +got):\n%s", diff)
			}
			want := &workitem.GitHubProblem{Tool: "github.com", Fix: tc.fix}
			if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPollOnce_A404ForOneRepoLeavesGitHubOK(t *testing.T) {
	// Given GitHub answering 404, as for a repo that does not exist
	fake := &fakeGitHub{}
	f := newPoller(t, fake)
	fake.answerWith(http.StatusNotFound)

	// When polling once
	err := f.poller.PollOnce(t.Context())

	// Then the poll fails but no GitHub problem is stored
	if err == nil {
		t.Error("PollOnce error = nil, want the 404")
	}
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
}

func TestPollOnce_AWholeBodyAfterACutOffOneClearsTheProblem(t *testing.T) {
	// Given a poll whose answer broke off
	fake := &fakeGitHub{cutOff: true}
	f := newPoller(t, fake)
	_ = f.poller.PollOnce(t.Context())

	// When GitHub answers whole again and the poller polls
	fake.cutOffBodies(false)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then there is no problem
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
}

func TestPollOnce_ASuccessfulPollClearsTheProblem(t *testing.T) {
	// Given a poll answered 401
	fake := &fakeGitHub{}
	f := newPoller(t, fake)
	fake.answerWith(http.StatusUnauthorized)
	_ = f.poller.PollOnce(t.Context())

	// When GitHub answers again and the poller polls
	fake.answerWith(0)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then there is no problem
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
}

func TestPollOnce_AFailedPollAdmitsNothingFurtherThatRound(t *testing.T) {
	// Given two repos where GitHub refuses the token
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/gadgets": {{number: 3, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	f.poller.Repos = []string{"acme/widgets", "acme/gadgets"}
	fake.answerWith(http.StatusUnauthorized)

	// When polling once
	before := len(fake.requestedPaths())
	_ = f.poller.PollOnce(t.Context())

	// Then GitHub was asked only once
	if got := len(fake.requestedPaths()) - before; got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestPollOnce_AGoodPollAfterA403ClearsTheProblem(t *testing.T) {
	// Given a poll answered 403
	fake := &fakeGitHub{}
	f := newPoller(t, fake)
	fake.answerWith(http.StatusForbidden)
	_ = f.poller.PollOnce(t.Context())

	// When GitHub answers again and the poller polls
	fake.answerWith(0)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then there is no problem
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
}

// useShortTimeout makes the poller read the fake GitHub with a client that gives up on a request after 250ms.
func (f pollFixture) useShortTimeout() {
	httpClient := f.server.Client()
	httpClient.Timeout = 250 * time.Millisecond
	f.useClient(&github.Client{BaseURL: f.server.URL, HTTP: httpClient, Tokens: staticToken("t")})
}

func TestPollOnce_ABodyStalledAfterAnAdmittingPollKeepsTheItemAndStoresCheckTheNetwork(t *testing.T) {
	// Given a client with a short timeout, a poll that admitted acme/widgets#7, then GitHub stalling mid-body
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	f.useShortTimeout()
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	stall := make(chan struct{})
	t.Cleanup(func() { close(stall) })
	fake.stallBodies(stall)

	// When polling again
	_ = f.poller.PollOnce(t.Context())

	// Then the item is still stored and the problem is github.com, fixed by checking the network
	if diff := cmp.Diff([]int{7}, f.issues(t)); diff != "" {
		t.Errorf("stored issues (-want +got):\n%s", diff)
	}
	want := &workitem.GitHubProblem{Tool: "github.com", Fix: "check this machine's network connection"}
	if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
		t.Errorf("problem (-want +got):\n%s", diff)
	}
}

func TestPollOnce_AGoodPollAfterAStalledBodyClearsTheProblem(t *testing.T) {
	// Given a client with a short timeout and a poll whose answer stalled mid-body
	fake := &fakeGitHub{}
	f := newPoller(t, fake)
	f.useShortTimeout()
	stall := make(chan struct{})
	t.Cleanup(func() { close(stall) })
	fake.stallBodies(stall)
	_ = f.poller.PollOnce(t.Context())

	// When GitHub answers whole again and the poller polls
	fake.stallBodies(nil)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Then there is no problem
	if problem := f.poller.Problem(); problem != nil {
		t.Errorf("problem = %+v, want nil", problem)
	}
}

// failingStore is the real store with HasWorkItem or InsertWorkItem failing, as a full disk would.
type failingStore struct {
	workitem.Store
	failHas, failInsert bool
}

var errDiskFull = errors.New("disk full")

func (s failingStore) HasWorkItem(ctx context.Context, repo string, issue int) (bool, error) {
	if s.failHas {
		return false, errDiskFull
	}
	return s.Store.HasWorkItem(ctx, repo, issue)
}

func (s failingStore) InsertWorkItem(ctx context.Context, w workitem.WorkItem) (int, error) {
	if s.failInsert {
		return 0, errDiskFull
	}
	return s.Store.InsertWorkItem(ctx, w)
}

func TestPollOnce_AStoreFailureAfterAGitHubProblemKeepsTheProblem(t *testing.T) {
	cases := []struct {
		name  string
		store failingStore
	}{
		{name: "HasWorkItem fails", store: failingStore{failHas: true}},
		{name: "InsertWorkItem fails", store: failingStore{failInsert: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a poll GitHub answered 503, then GitHub listing a new labelled issue and a store that fails
			fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
			f := newPoller(t, fake)
			fake.answerWith(http.StatusServiceUnavailable)
			_ = f.poller.PollOnce(t.Context())
			fake.answerWith(0)
			tc.store.Store = f.store
			f.poller.Store = tc.store

			// When polling again
			err := f.poller.PollOnce(t.Context())

			// Then the poll fails with the store error and the 503 problem is still stored
			if !errors.Is(err, errDiskFull) {
				t.Errorf("PollOnce error = %v, want the store's error", err)
			}
			want := &workitem.GitHubProblem{
				Tool: "github.com", Fix: "wait for GitHub to answer again; it answered 503 Service Unavailable",
			}
			if diff := cmp.Diff(want, f.poller.Problem()); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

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
	// Given /user answering Bot-User, and acme/widgets#7 whose labels events say bot-user added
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
	// Given #7 labelled by factory-bot, the token's would-be login, which is not listed, and a GitHub refusing both
	// /user and /installation/repositories, so the token's login is unknown
	fake := &fakeGitHub{repos: map[string][]fakeIssue{"acme/widgets": {{number: 7, labels: []string{"factory:g", "ready"}}}}}
	f := newPoller(t, fake)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" || r.URL.Path == "/installation/repositories" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(refusing.Close)
	client := &github.Client{BaseURL: refusing.URL, HTTP: refusing.Client(), Tokens: staticToken("t")}
	f.poller.Issues = client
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
