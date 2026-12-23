package github_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

type staticToken string

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }

// fakeGitHub answers every request from pages by the page query value ("" for the first) and records each request.
type fakeGitHub struct {
	mu       sync.Mutex
	requests []*http.Request
	pages    map[string][]map[string]any
	next     map[string]string
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(context.WithoutCancel(r.Context())))
	f.mu.Unlock()
	page := r.URL.Query().Get("page")
	if next, ok := f.next[page]; ok {
		w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=`+next+`>; rel="next", <http://x/last>; rel="last"`)
	}
	items := f.pages[page]
	if items == nil {
		items = []map[string]any{}
	}
	_ = json.NewEncoder(w).Encode(items)
}

func (f *fakeGitHub) recorded() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

func issueJSON(number int, labels ...string) map[string]any {
	ls := make([]map[string]any, 0, len(labels))
	for _, l := range labels {
		ls = append(ls, map[string]any{"name": l})
	}
	return map[string]any{
		"number": number, "title": "Title", "body": "Body", "created_at": "2026-12-01T10:00:00Z",
		"user": map[string]any{"login": "octo"}, "labels": ls,
	}
}

func TestListOpenIssues_ReturnsTheIssueFieldsAndAsksForOpenIssuesWithTheLabel(t *testing.T) {
	// Given a fake GitHub with one labelled issue and one pull request
	pr := issueJSON(8, "factory:g")
	pr["pull_request"] = map[string]any{"url": "x"}
	fake := &fakeGitHub{pages: map[string][]map[string]any{"": {issueJSON(7, "factory:g", "ready"), pr}}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing acme/widgets' open issues labelled factory:g
	got, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then both come back with their fields, and the request asked for open issues with the label, 100 a page
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	want := []github.Issue{
		{Number: 7, Title: "Title", Body: "Body", Author: "octo", CreatedAt: created, Labels: []string{"factory:g", "ready"}},
		{
			Number: 8, Title: "Title", Body: "Body", Author: "octo", CreatedAt: created, Labels: []string{"factory:g"},
			PullRequest: true,
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
	req := fake.recorded()[0]
	q := req.URL.Query()
	if req.URL.Path != "/repos/acme/widgets/issues" || q.Get("state") != "open" || q.Get("labels") != "factory:g" ||
		q.Get("per_page") != "100" {
		t.Errorf("request = %s, want /repos/acme/widgets/issues?state=open&labels=factory:g&per_page=100", req.URL)
	}
}

func TestListOpenIssues_FollowsTheNextLinkAcrossPages(t *testing.T) {
	// Given a fake GitHub with issues on two pages linked by Link: rel="next"
	fake := &fakeGitHub{
		pages: map[string][]map[string]any{"": {issueJSON(1)}, "2": {issueJSON(2)}},
		next:  map[string]string{"": "2"},
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing the open issues
	got, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")
	if err != nil {
		t.Fatal(err)
	}

	// Then the issues of both pages come back
	var numbers []int
	for _, i := range got {
		numbers = append(numbers, i.Number)
	}
	if diff := cmp.Diff([]int{1, 2}, numbers); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func TestListOpenIssues_SendsOnlyGETsWithTheBearerToken(t *testing.T) {
	// Given a fake GitHub with two pages and a token source
	fake := &fakeGitHub{
		pages: map[string][]map[string]any{"": {issueJSON(1)}, "2": {issueJSON(2)}},
		next:  map[string]string{"": "2"},
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing the open issues
	if _, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g"); err != nil {
		t.Fatal(err)
	}

	// Then every request is a GET carrying Authorization: Bearer t1
	reqs := fake.recorded()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	for _, r := range reqs {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer t1" {
			t.Errorf("request %s %s with Authorization %q, want GET with Bearer t1", r.Method, r.URL,
				r.Header.Get("Authorization"))
		}
	}
}

func TestListOpenIssues_FailsOnANon200Answer(t *testing.T) {
	// Given a GitHub answering 401
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Bad credentials", http.StatusUnauthorized)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing the open issues
	_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

	// Then it fails
	if err == nil {
		t.Error("ListOpenIssues succeeded, want an error")
	}
}

// fakeGH writes a gh script printing token to stdout and returns its path.
func fakeGH(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gh")
	script := "#!/bin/sh\n[ \"$1 $2\" = \"auth token\" ] || exit 1\necho 'from-gh'\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func envOf(vars map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

func TestEnvOrGH_PrefersGITHUB_TOKENOverGH(t *testing.T) {
	// Given GITHUB_TOKEN set and a gh printing another token
	source := github.EnvOrGH{
		LookupEnv: envOf(map[string]string{"GITHUB_TOKEN": "from-env"}),
		GHToken:   github.GHAuthToken(fakeGH(t)),
	}

	// When asking for a token
	got, err := source.Token(t.Context())

	// Then it is GITHUB_TOKEN's value
	if err != nil || got != "from-env" {
		t.Errorf("Token = %q, %v; want from-env", got, err)
	}
}

func TestEnvOrGH_UsesTheTrimmedGHTokenWhenGITHUB_TOKENIsUnset(t *testing.T) {
	// Given no GITHUB_TOKEN and a gh printing a token and a newline
	source := github.EnvOrGH{LookupEnv: envOf(nil), GHToken: github.GHAuthToken(fakeGH(t))}

	// When asking for a token
	got, err := source.Token(t.Context())

	// Then it is gh's token without the newline
	if err != nil || got != "from-gh" {
		t.Errorf("Token = %q, %v; want from-gh", got, err)
	}
}

func TestEnvOrGH_FailsWithErrNoTokenWhenNeitherGivesOne(t *testing.T) {
	// Given no GITHUB_TOKEN and a gh that fails
	source := github.EnvOrGH{
		LookupEnv: envOf(nil),
		GHToken:   github.GHAuthToken(filepath.Join(t.TempDir(), "no-such-gh")),
	}

	// When asking for a token
	_, err := source.Token(t.Context())

	// Then the error is ErrNoToken
	if !errors.Is(err, github.ErrNoToken) {
		t.Errorf("Token error = %v, want ErrNoToken", err)
	}
}

func TestClient_SendsTheTokenSourcesChoiceToGitHub(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "GITHUB_TOKEN set", env: map[string]string{"GITHUB_TOKEN": "from-env"}, want: "Bearer from-env"},
		{name: "GITHUB_TOKEN unset", env: nil, want: "Bearer from-gh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a fake GitHub and the env-or-gh token source with a gh printing from-gh
			fake := &fakeGitHub{}
			server := httptest.NewServer(fake)
			defer server.Close()
			tokens := github.EnvOrGH{LookupEnv: envOf(tc.env), GHToken: github.GHAuthToken(fakeGH(t))}
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: tokens}

			// When listing the open issues
			if _, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g"); err != nil {
				t.Fatal(err)
			}

			// Then the fake GitHub sees the chosen token
			if got := fake.recorded()[0].Header.Get("Authorization"); got != tc.want {
				t.Errorf("Authorization = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestListOpenIssues_A401SaysWhichSourceGaveTheRefusedToken(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "GITHUB_TOKEN set", env: map[string]string{"GITHUB_TOKEN": "from-env"}, want: github.SourceEnv},
		{name: "GITHUB_TOKEN unset", env: nil, want: github.SourceGH},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a GitHub answering 401 and the env-or-gh token source
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			}))
			defer server.Close()
			tokens := github.EnvOrGH{LookupEnv: envOf(tc.env), GHToken: github.GHAuthToken(fakeGH(t))}
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: tokens}

			// When listing the open issues
			_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

			// Then the error is an UnauthorizedError naming the token's source
			var unauthorized *github.UnauthorizedError
			if !errors.As(err, &unauthorized) {
				t.Fatalf("error = %v, want an UnauthorizedError", err)
			}
			if unauthorized.Source != tc.want {
				t.Errorf("Source = %q, want %q", unauthorized.Source, tc.want)
			}
		})
	}
}

func TestListOpenIssues_AnUnreachableGitHubGivesAURLError(t *testing.T) {
	// Given a GitHub server that has been closed
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := &github.Client{BaseURL: server.URL, Tokens: staticToken("t1")}

	// When listing the open issues
	_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

	// Then the error is a *url.Error and not an UnauthorizedError
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		t.Fatalf("error = %v, want a *url.Error", err)
	}
	var unauthorized *github.UnauthorizedError
	if errors.As(err, &unauthorized) {
		t.Errorf("error = %v, want no UnauthorizedError", err)
	}
}

func TestListOpenIssues_ABodyThatStallsPastTheClientTimeoutGivesABodyReadError(t *testing.T) {
	// Given a GitHub that sends 200 and part of an array, then stalls, and a client with a 100ms timeout
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"number": 7, "title": "Iss`))
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush the partial body: %v", err)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	httpClient := server.Client()
	httpClient.Timeout = 100 * time.Millisecond
	client := &github.Client{BaseURL: server.URL, HTTP: httpClient, Tokens: staticToken("t1")}

	// When listing the open issues
	_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

	// Then the error is a *BodyReadError and not a *json.SyntaxError
	var bodyErr *github.BodyReadError
	if !errors.As(err, &bodyErr) {
		t.Fatalf("error = %v, want a *github.BodyReadError", err)
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		t.Errorf("error = %v, want no *json.SyntaxError", err)
	}
}

func TestListOpenIssues_AWholeButMalformedBodyStaysAJSONSyntaxError(t *testing.T) {
	// Given a GitHub that answers 200 with the complete but malformed body [{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{}}`))
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing the open issues
	_, err := client.ListOpenIssues(t.Context(), "acme/widgets", "factory:g")

	// Then the error is a *json.SyntaxError and not a *BodyReadError
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("error = %v, want a *json.SyntaxError", err)
	}
	var bodyErr *github.BodyReadError
	if errors.As(err, &bodyErr) {
		t.Errorf("error = %v, want no *github.BodyReadError", err)
	}
}

func TestListIssues_AsksForTheNewestIssuesInTheStateWithTheLabelAndLeavesPullRequestsOut(t *testing.T) {
	// Given a fake GitHub with two issues and a pull request between them
	pr := issueJSON(8)
	pr["pull_request"] = map[string]any{"url": "x"}
	fake := &fakeGitHub{pages: map[string][]map[string]any{"": {issueJSON(9, "bug"), pr, issueJSON(7, "bug")}}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing up to 30 closed issues of acme/widgets labelled bug
	got, err := client.ListIssues(t.Context(), "acme/widgets", "closed", "bug", 30)
	if err != nil {
		t.Fatal(err)
	}

	// Then the two issues come back in GitHub's order, and the request asked for them newest first
	var numbers []int
	for _, i := range got {
		numbers = append(numbers, i.Number)
	}
	if diff := cmp.Diff([]int{9, 7}, numbers); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
	req := fake.recorded()[0]
	want := url.Values{
		"state": {"closed"}, "labels": {"bug"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"30"},
	}
	if diff := cmp.Diff(want, req.URL.Query()); req.URL.Path != "/repos/acme/widgets/issues" || diff != "" {
		t.Errorf("request %s, query (-want +got):\n%s", req.URL.Path, diff)
	}
}

func TestListIssues_AsksForOpenIssuesWithoutALabelByDefault(t *testing.T) {
	// Given a fake GitHub
	fake := &fakeGitHub{}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing issues with no state and no label
	if _, err := client.ListIssues(t.Context(), "acme/widgets", "", "", 30); err != nil {
		t.Fatal(err)
	}

	// Then the request asked for open issues and named no label
	q := fake.recorded()[0].URL.Query()
	if q.Get("state") != "open" || q.Has("labels") {
		t.Errorf("query = %v, want state=open and no labels", q)
	}
}

func TestListIssues_StopsAtTheLimitAcrossPages(t *testing.T) {
	// Given a fake GitHub with two issues on each of three linked pages
	fake := &fakeGitHub{
		pages: map[string][]map[string]any{
			"": {issueJSON(6), issueJSON(5)}, "2": {issueJSON(4), issueJSON(3)}, "3": {issueJSON(2), issueJSON(1)},
		},
		next: map[string]string{"": "2", "2": "3"},
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing up to 3 issues
	got, err := client.ListIssues(t.Context(), "acme/widgets", "all", "", 3)
	if err != nil {
		t.Fatal(err)
	}

	// Then the newest 3 come back, and the third page was never asked for
	var numbers []int
	for _, i := range got {
		numbers = append(numbers, i.Number)
	}
	if diff := cmp.Diff([]int{6, 5, 4}, numbers); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
	if n := len(fake.recorded()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

func TestListIssues_A401IsAnUnauthorizedError(t *testing.T) {
	// Given a fake GitHub that refuses every token
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing issues
	_, err := client.ListIssues(t.Context(), "acme/widgets", "", "", 30)

	// Then the error is an *UnauthorizedError
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Errorf("err = %v, want an *UnauthorizedError", err)
	}
}

func TestLogin_ReadsTheLoginFromViewerOnce(t *testing.T) {
	// Given a fake GitHub answering GraphQL's viewer with login factory-bot
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if !strings.Contains(string(body), "viewer") || !strings.Contains(string(body), "login") {
			http.Error(w, `{"message":"unexpected query"}`, http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"factory-bot"}}}`)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When asking for the login twice
	first, err := client.Login(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.Login(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Then both answers are factory-bot and GitHub was asked once, with a POST to /graphql
	if first != "factory-bot" || second != "factory-bot" {
		t.Errorf("logins = %q, %q, want factory-bot twice", first, second)
	}
	mu.Lock()
	defer mu.Unlock()
	if diff := cmp.Diff([]string{"POST /graphql"}, requests); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
}

func TestCurrentLogin_ReadsTheLoginFromGitHubAgainAfterAKeptLogin(t *testing.T) {
	// Given a client that kept login vega, whose token then belongs to altair
	var mu sync.Mutex
	login := "vega"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+login+`"}}}`)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	if _, err := client.Login(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	login = "altair"
	mu.Unlock()

	// When asking for the current login
	got := client.CurrentLogin(t.Context())

	// Then it is altair
	if got != "altair" {
		t.Errorf("CurrentLogin = %q, want altair", got)
	}
}

func TestLogin_A401IsAnUnauthorizedError(t *testing.T) {
	// Given a fake GitHub that refuses every token
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When asking for the login
	_, err := client.Login(t.Context())

	// Then the error is an *UnauthorizedError
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Errorf("err = %v, want an *UnauthorizedError", err)
	}
}

// loginGitHub answers POST /graphql with logins' next entry (a login, a status code as "403", or a raw GraphQL body
// starting with "{"), /repos/acme/widgets/issues with issuesStatus when not zero, and records every path.
type loginGitHub struct {
	mu           sync.Mutex
	logins       []string
	issuesStatus int
	paths        []string
}

func (f *loginGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.URL.Path)
	answer := func(body string) {
		if code, err := strconv.Atoi(body); err == nil {
			http.Error(w, `{"message":"refused"}`, code)
			return
		}
		_, _ = io.WriteString(w, body)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/graphql" {
		login := f.logins[0]
		if len(f.logins) > 1 {
			f.logins = f.logins[1:]
		}
		if _, err := strconv.Atoi(login); err == nil || strings.HasPrefix(login, "{") {
			answer(login)
			return
		}
		answer(`{"data":{"viewer":{"login":"` + login + `"}}}`)
		return
	}
	if f.issuesStatus != 0 {
		answer(strconv.Itoa(f.issuesStatus))
		return
	}
	answer("[]")
}

func (f *loginGitHub) loginReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Count(strings.Join(f.paths, " "), "/graphql")
}

func TestLogin_AnswersTheViewersLogin(t *testing.T) {
	cases := []struct {
		name  string
		login string
	}{
		{name: "user token", login: "octocat"},
		{name: "App installation token", login: "schematicx[bot]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given a fake GitHub whose viewer is the case's login
			fake := &loginGitHub{logins: []string{tc.login}}
			server := httptest.NewServer(fake)
			defer server.Close()
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

			// When asking for the login
			login, err := client.Login(t.Context())

			// Then the login is the viewer's
			if err != nil || login != tc.login {
				t.Errorf("Login = %q, %v; want %q", login, err, tc.login)
			}
		})
	}
}

func TestLogin_IsUnknownWhenGraphQLAnswersErrors(t *testing.T) {
	// Given a fake GitHub answering /graphql with a GraphQL error
	fake := &loginGitHub{logins: []string{`{"errors":[{"message":"Resource not accessible by integration"}]}`}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When asking for the login
	login, err := client.Login(t.Context())

	// Then the login is unknown with an error
	if login != "" || err == nil {
		t.Errorf("Login = %q, %v; want an unknown login and an error", login, err)
	}
}

func TestTokenTrust_ResolvedReadsTheLoginAgainAfterAKeptReadThatNamedNoLogin(t *testing.T) {
	tests := []struct {
		name  string
		first string
	}{
		{name: "a GraphQL error", first: `{"errors":[{"message":"Something went wrong"}]}`},
		{name: "a 403 refusal", first: "403"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given token trust whose viewer read answered the case's failure, kept by a lookup, and GitHub then
			// answering login factory-bot
			fake := &loginGitHub{logins: []string{tt.first, "factory-bot"}}
			server := httptest.NewServer(fake)
			defer server.Close()
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
			trust := github.NewTokenTrust(t.Context(), client, nil)
			if own := trust.TokenLogin(); own != "" {
				t.Fatalf("first TokenLogin = %q, want unknown", own)
			}

			// When resolving it
			resolved := trust.Resolved(t.Context())

			// Then the resolved token's login is factory-bot
			if own := resolved.TokenLogin(); own != "factory-bot" {
				t.Errorf("resolved TokenLogin = %q, want factory-bot", own)
			}
		})
	}
}

func TestTokenTrust_KeepsAReadThatNamedNoLoginForItsLookups(t *testing.T) {
	// Given token trust whose viewer read answered a GraphQL error, and GitHub then answering login factory-bot
	fake := &loginGitHub{logins: []string{`{"errors":[{"message":"Something went wrong"}]}`, "factory-bot"}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	trust := github.NewTokenTrust(t.Context(), client, nil)
	trust.TokenLogin()

	// When looking the token's login up again
	own := trust.TokenLogin()

	// Then it is still unknown, so lookups outside Resolved ask GitHub no more
	if own != "" {
		t.Errorf("TokenLogin = %q, want unknown", own)
	}
}

func TestLogin_IsUnknownWhenViewerIsRefusedAndTheClientStillServesOtherCalls(t *testing.T) {
	// Given a fake GitHub refusing /graphql with 403, but listing issues
	fake := &loginGitHub{logins: []string{"403"}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When asking for the login and then listing issues
	login, loginErr := client.Login(t.Context())
	issues, listErr := client.ListIssues(t.Context(), "acme/widgets", "", "", 30)

	// Then the login is unknown with an error, and the issues list still answers
	if login != "" || loginErr == nil {
		t.Errorf("Login = %q, %v; want an unknown login and an error", login, loginErr)
	}
	if listErr != nil || len(issues) != 0 {
		t.Errorf("ListIssues = %v, %v; want no issues and no error", issues, listErr)
	}
}

func TestLogin_ReadsViewerAgainAfterACallAnswers401(t *testing.T) {
	// Given a fake GitHub answering viewer with old-bot then new-bot, and a client that has read old-bot
	fake := &loginGitHub{logins: []string{"old-bot", "new-bot"}, issuesStatus: http.StatusUnauthorized}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	if _, err := client.Login(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When a call answers 401 and the login is asked for again
	_, _ = client.ListIssues(t.Context(), "acme/widgets", "", "", 30)
	login, err := client.Login(t.Context())

	// Then /graphql was read a second time and the login is new-bot
	if err != nil || login != "new-bot" {
		t.Errorf("Login = %q, %v; want new-bot", login, err)
	}
	if got := fake.loginReads(); got != 2 {
		t.Errorf("/graphql reads = %d, want 2", got)
	}
}

func TestLogin_KeepsTheLoginWhileNoCallAnswers401(t *testing.T) {
	// Given a fake GitHub answering viewer with old-bot then new-bot and listing issues, and a client that read old-bot
	fake := &loginGitHub{logins: []string{"old-bot", "new-bot"}}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	if _, err := client.Login(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When a call succeeds and the login is asked for again
	if _, err := client.ListIssues(t.Context(), "acme/widgets", "", "", 30); err != nil {
		t.Fatal(err)
	}
	login, err := client.Login(t.Context())

	// Then /graphql was read once and the login is still old-bot
	if err != nil || login != "old-bot" {
		t.Errorf("Login = %q, %v; want old-bot", login, err)
	}
	if got := fake.loginReads(); got != 1 {
		t.Errorf("/graphql reads = %d, want 1", got)
	}
}

func TestTokenTrust_TrustsTheTokensNewLoginAfterA401(t *testing.T) {
	// Given token trust over a client whose viewer answers old-bot then new-bot, and which has read old-bot
	fake := &loginGitHub{logins: []string{"old-bot", "new-bot"}, issuesStatus: http.StatusUnauthorized}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	trust := github.NewTokenTrust(t.Context(), client, nil)
	if !trust.Trusted("old-bot") {
		t.Fatal("old-bot not trusted before the 401")
	}

	// When a call answers 401
	_, _ = client.ListIssues(t.Context(), "acme/widgets", "", "", 30)

	// Then new-bot is trusted and old-bot is not
	if !trust.Trusted("new-bot") || trust.Trusted("old-bot") {
		t.Errorf("Trusted(new-bot) = %v, Trusted(old-bot) = %v; want true, false",
			trust.Trusted("new-bot"), trust.Trusted("old-bot"))
	}
}

func labelEvent(event, label, actor, at string) map[string]any {
	return map[string]any{
		"event": event, "label": map[string]any{"name": label}, "actor": map[string]any{"login": actor}, "created_at": at,
	}
}

func TestLabelAdders_NamesTheActorOfTheLatestLabeledEventPerLabelAcrossPages(t *testing.T) {
	// Given events over two pages: ready added by alice then bob, factory:g added by carol then unlabelled by dave,
	// bug added by erin and closed by frank
	fake := &fakeGitHub{
		pages: map[string][]map[string]any{
			"": {
				labelEvent("labeled", "ready", "alice", "2026-12-01T10:00:00Z"),
				labelEvent("labeled", "factory:g", "carol", "2026-12-01T10:01:00Z"),
				labelEvent("labeled", "bug", "erin", "2026-12-01T10:02:00Z"),
			},
			"2": {
				labelEvent("unlabeled", "factory:g", "dave", "2026-12-01T11:00:00Z"),
				{"event": "closed", "actor": map[string]any{"login": "frank"}, "created_at": "2026-12-01T11:01:00Z"},
				labelEvent("labeled", "ready", "bob", "2026-12-01T12:00:00Z"),
			},
		},
		next: map[string]string{"": "2"},
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading who added each label of acme/widgets#7
	got, err := client.LabelAdders(t.Context(), "acme/widgets", 7)
	if err != nil {
		t.Fatal(err)
	}

	// Then ready names bob, factory:g carol and bug erin, read from the issue's events
	want := map[string]string{"ready": "bob", "factory:g": "carol", "bug": "erin"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("label adders (-want +got):\n%s", diff)
	}
	if path := fake.recorded()[0].URL.Path; path != "/repos/acme/widgets/issues/7/events" {
		t.Errorf("path = %s, want /repos/acme/widgets/issues/7/events", path)
	}
}

func TestLatestLabelAdders_TakesTheLaterOfTwoEventsAtTheSameTimeByListOrder(t *testing.T) {
	// Given two labeled events for ready at the same instant, by alice then bob
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	events := []github.LabelEvent{{Label: "ready", Actor: "alice", CreatedAt: at}, {Label: "ready", Actor: "bob", CreatedAt: at}}

	// When picking the latest adder per label
	got := github.LatestLabelAdders(events)

	// Then ready names bob
	if diff := cmp.Diff(map[string]string{"ready": "bob"}, got); diff != "" {
		t.Errorf("label adders (-want +got):\n%s", diff)
	}
}

func TestLatestLabelAdders_KeepsALaterEventListedBeforeAnEarlierOne(t *testing.T) {
	// Given a labeled event for ready by bob listed before an earlier one by alice
	events := []github.LabelEvent{
		{Label: "ready", Actor: "bob", CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		{Label: "ready", Actor: "alice", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
	}

	// When picking the latest adder per label
	got := github.LatestLabelAdders(events)

	// Then ready names bob
	if diff := cmp.Diff(map[string]string{"ready": "bob"}, got); diff != "" {
		t.Errorf("label adders (-want +got):\n%s", diff)
	}
}

func TestTrust_TrustsTheTokensLoginInAnyCaseAndNobodyElse(t *testing.T) {
	cases := []struct {
		name, login, asked string
		want               bool
	}{
		{name: "same login", login: "factory-bot", asked: "factory-bot", want: true},
		{name: "other case", login: "Bot-User", asked: "bot-user", want: true},
		{name: "stranger", login: "factory-bot", asked: "mallory", want: false},
		{name: "unknown login", login: "", asked: "", want: false},
		{name: "unknown login asked a name", login: "", asked: "mallory", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given trust built from the token's login
			trust := github.NewTrust(tc.login, nil)

			// When asking whether the login is trusted
			got := trust.Trusted(tc.asked)

			// Then it is trusted only when it is the token's login
			if got != tc.want {
				t.Errorf("Trusted(%q) with login %q = %v, want %v", tc.asked, tc.login, got, tc.want)
			}
		})
	}
}

func TestTrust_TrustsTheListedLoginsInAnyCaseBesideTheTokensLogin(t *testing.T) {
	cases := []struct {
		name, login, asked string
		want               bool
	}{
		{name: "token's login", login: "factory-bot", asked: "factory-bot", want: true},
		{name: "listed login in other case", login: "factory-bot", asked: "ALICE", want: true},
		{name: "second listed login", login: "factory-bot", asked: "bob", want: true},
		{name: "stranger", login: "factory-bot", asked: "mallory", want: false},
		{name: "unknown login, listed login", login: "", asked: "alice", want: true},
		{name: "unknown login, stranger", login: "", asked: "mallory", want: false},
		{name: "unknown login, empty login", login: "", asked: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given trust built from the token's login and the list alice, Bob
			trust := github.NewTrust(tc.login, []string{"alice", "Bob"})

			// When asking whether the login is trusted
			got := trust.Trusted(tc.asked)

			// Then it is trusted only when it is the token's login or a listed one
			if got != tc.want {
				t.Errorf("Trusted(%q) with login %q = %v, want %v", tc.asked, tc.login, got, tc.want)
			}
		})
	}
}

func TestTokenTrust_ResolvedReadsTheLoginOnceEvenWhenGitHubCannotBeReached(t *testing.T) {
	// Given token trust over a client whose /graphql drops every connection without an answer, and alice listed
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reads.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	trust := github.NewTokenTrust(t.Context(), client, []string{"alice"})

	// When resolving it and then asking about two unlisted logins, the token's own login and alice
	resolved := trust.Resolved(t.Context())
	mallory, bob, own, alice := resolved.Trusted("mallory"), resolved.Trusted("bob"), resolved.TokenLogin(),
		resolved.Trusted("alice")

	// Then GitHub was asked for the login once, only alice is trusted and the token's login is unknown
	if got := reads.Load(); got != 1 {
		t.Errorf("/graphql reads = %d, want 1", got)
	}
	if mallory || bob || own != "" || !alice {
		t.Errorf("Trusted(mallory) = %t, Trusted(bob) = %t, TokenLogin = %q, Trusted(alice) = %t; want false, false, "+
			"\"\", true", mallory, bob, own, alice)
	}
}

func TestLogin_ReturnsTheContextsErrorWhileAnotherReadIsWaitedOn(t *testing.T) {
	// Given a fake GitHub that holds a first login read until the test ends
	arrived := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-release
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"factory-bot"}}}`)
	}))
	defer server.Close()
	defer close(release)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
	go func() { _, _ = client.Login(context.WithoutCancel(t.Context())) }()
	<-arrived

	// When a second read asks for the login with a context that is already done
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := client.Login(ctx)

	// Then it returns the context's error without waiting for the first read
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
