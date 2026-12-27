package github_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

type pullRequest struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// pullGitHub records each request and answers it with answer, or, when pages is set, with the page keyed by the
// GraphQL request's after variable ("" when it is null).
type pullGitHub struct {
	answer   string
	pages    map[string]pullPage
	requests []pullRequest
}

// pullPage is one GraphQL answer of pullGitHub; a zero status is 200.
type pullPage struct {
	status int
	body   string
}

func (f *pullGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, pullRequest{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body),
	})
	if f.pages != nil {
		var request struct {
			Variables struct {
				After *string `json:"after"`
			} `json:"variables"`
		}
		_ = json.Unmarshal(body, &request)
		after := ""
		if request.Variables.After != nil {
			after = *request.Variables.After
		}
		page, ok := f.pages[after]
		if !ok {
			http.Error(w, "no page after "+after, http.StatusNotFound)
			return
		}
		if page.status != 0 {
			w.WriteHeader(page.status)
		}
		_, _ = w.Write([]byte(page.body))
		return
	}
	if r.Method == http.MethodPost {
		w.WriteHeader(http.StatusCreated)
	}
	_, _ = w.Write([]byte(f.answer))
}

func newPullClient(t *testing.T, fake *pullGitHub) *github.Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
}

func TestOpenPullRequest_PostsTitleHeadBaseAndBodyAndAnswersTheNewPR(t *testing.T) {
	// Given a fake GitHub that answers the new PR #12
	fake := &pullGitHub{answer: `{"number":12,"html_url":"https://github.com/acme/widgets/pull/12","state":"open"}`}
	client := newPullClient(t, fake)

	// When opening a PR from schematicx/G-1-x into main
	pr, err := client.OpenPullRequest(t.Context(), "acme/widgets", "Label the button", "schematicx/G-1-x", "main",
		"Closes #7")
	// Then one POST to the pulls carries title, head, base and body, and the answer is PR #12
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost ||
		fake.requests[0].Path != "/repos/acme/widgets/pulls" {
		t.Fatalf("requests = %+v, want one POST /repos/acme/widgets/pulls", fake.requests)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &body); err != nil {
		t.Fatalf("body %q: %v", fake.requests[0].Body, err)
	}
	wantBody := map[string]string{
		"title": "Label the button", "head": "schematicx/G-1-x", "base": "main", "body": "Closes #7",
	}
	if diff := cmp.Diff(wantBody, body); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
	want := github.PullRequest{Number: 12, URL: "https://github.com/acme/widgets/pull/12", State: "open"}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestFindPullRequest_AsksForTheOwnersBranchInAnyStateAndAnswersTheFirstMatch(t *testing.T) {
	// Given a fake GitHub with a merged PR #3 and a closed PR #2 for the branch
	fake := &pullGitHub{answer: `[` +
		`{"number":3,"html_url":"https://github.com/acme/widgets/pull/3","state":"closed","merged_at":"2026-12-01T10:00:00Z"},` +
		`{"number":2,"html_url":"https://github.com/acme/widgets/pull/2","state":"closed","merged_at":null}]`}
	client := newPullClient(t, fake)

	// When finding the PR of acme's branch schematicx/G-1-x
	pr, err := client.FindPullRequest(t.Context(), "acme/widgets", "acme", "schematicx/G-1-x")
	// Then GitHub is asked for that head in any state and the answer is the merged PR #3
	if err != nil {
		t.Fatal(err)
	}
	wantReq := []pullRequest{{
		Method: http.MethodGet, Path: "/repos/acme/widgets/pulls", Query: "head=acme%3Aschematicx%2FG-1-x&state=all",
	}}
	if diff := cmp.Diff(wantReq, fake.requests); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
	want := &github.PullRequest{
		Number: 3, URL: "https://github.com/acme/widgets/pull/3", State: "closed", Merged: true,
		MergedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestFindPullRequest_AnswersNilWhenTheBranchHasNoPR(t *testing.T) {
	// Given a fake GitHub with no PR for the branch
	client := newPullClient(t, &pullGitHub{answer: `[]`})

	// When finding the PR of acme's branch schematicx/G-1-x
	pr, err := client.FindPullRequest(t.Context(), "acme/widgets", "acme", "schematicx/G-1-x")

	// Then the answer is nil without an error
	if err != nil || pr != nil {
		t.Errorf("FindPullRequest = %+v, %v, want nil, nil", pr, err)
	}
}

func TestPullRequest_GetsThePRByNumberAndAnswersItsStateMergeAndHead(t *testing.T) {
	// Given a fake GitHub with PR #12 merged at head abc123
	fake := &pullGitHub{answer: `{"number":12,"html_url":"https://github.com/acme/widgets/pull/12",` +
		`"state":"closed","merged_at":"2026-12-01T10:00:00Z","head":{"sha":"abc123"}}`}
	client := newPullClient(t, fake)

	// When reading PR #12
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 12)
	// Then GitHub is asked for that PR and the answer is closed, merged at 10:00, at head abc123
	if err != nil {
		t.Fatal(err)
	}
	wantReq := []pullRequest{{Method: http.MethodGet, Path: "/repos/acme/widgets/pulls/12"}}
	if diff := cmp.Diff(wantReq, fake.requests); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
	want := github.PullRequest{
		Number: 12, URL: "https://github.com/acme/widgets/pull/12", State: "closed", Merged: true, HeadSHA: "abc123",
		MergedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestCompareDiff_AsksForTheDiffMediaTypeAndAnswersTheRawText(t *testing.T) {
	// Given a fake GitHub that answers the diff of base111...head222 only when asked for the diff media type
	const diff = "diff --git a/x.go b/x.go\n+added\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/widgets/compare/base111...head222" ||
			r.Header.Get("Accept") != "application/vnd.github.diff" {
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(diff))
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the diff of head222 against base111
	got, err := client.CompareDiff(t.Context(), "acme/widgets", "base111", "head222")
	// Then the answer is the diff's text as GitHub sent it
	if err != nil {
		t.Fatal(err)
	}
	if got != diff {
		t.Errorf("diff = %q, want %q", got, diff)
	}
}

func TestReviewThreads_PostsTheQueryToGraphQLAndAnswersEachThreadWithItsComments(t *testing.T) {
	// Given a fake GitHub whose GraphQL answer has one resolved thread with two comments, one by a deleted account
	fake := &pullGitHub{answer: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
		`"pageInfo":{"hasNextPage":false},"nodes":[{"path":"x.go","line":4,"isResolved":true,"comments":{"nodes":[` +
		`{"id":"C1","author":{"login":"alice"},"body":"Rename this."},{"id":"C2","author":null,"body":"Gone."}]}}]}}}}}`}
	client := newPullClient(t, fake)

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)
	// Then one POST to /graphql names the repo, PR and no cursor, and the answer is the thread with both comments
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost || fake.requests[0].Path != "/graphql" {
		t.Fatalf("requests = %+v, want one POST /graphql", fake.requests)
	}
	var body struct {
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &body); err != nil {
		t.Fatalf("body %q: %v", fake.requests[0].Body, err)
	}
	wantVars := map[string]any{"owner": "acme", "name": "widgets", "number": float64(12), "after": nil}
	if diff := cmp.Diff(wantVars, body.Variables); diff != "" {
		t.Errorf("variables (-want +got):\n%s", diff)
	}
	want := []github.ReviewThread{{Path: "x.go", Line: 4, Resolved: true, Comments: []github.ReviewComment{
		{ID: "C1", Author: "alice", Body: "Rename this."}, {ID: "C2", Author: "", Body: "Gone."},
	}}}
	if diff := cmp.Diff(want, threads); diff != "" {
		t.Errorf("threads (-want +got):\n%s", diff)
	}
}

func TestReviewThreads_AnswersTheThreadIDAndWhetherEachAuthorIsABot(t *testing.T) {
	// Given a fake GitHub whose thread PRRT_1 has a comment by a Bot and then one by a User
	fake := &pullGitHub{answer: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
		`"pageInfo":{"hasNextPage":false},"nodes":[{"id":"PRRT_1","path":"x.go","line":4,"isResolved":false,` +
		`"comments":{"nodes":[{"id":"C1","author":{"__typename":"Bot","login":"coderabbitai"},"body":"Rename."},` +
		`{"id":"C2","author":{"__typename":"User","login":"alice"},"body":"Done."}]}}]}}}}}`}
	client := newPullClient(t, fake)

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)
	// Then the thread carries its id, the bot's comment is marked a bot's and the user's is not
	if err != nil {
		t.Fatal(err)
	}
	want := []github.ReviewThread{{ID: "PRRT_1", Path: "x.go", Line: 4, Comments: []github.ReviewComment{
		{ID: "C1", Author: "coderabbitai[bot]", AuthorIsBot: true, Body: "Rename."},
		{ID: "C2", Author: "alice", Body: "Done."},
	}}}
	if diff := cmp.Diff(want, threads); diff != "" {
		t.Errorf("threads (-want +got):\n%s", diff)
	}
}

func TestReviewThreads_AnswersEachAuthorByTheLoginRESTGives(t *testing.T) {
	tests := []struct {
		name   string
		author string
		want   string
	}{
		{name: "an app gets [bot]", author: `{"__typename":"Bot","login":"coderabbitai"}`, want: "coderabbitai[bot]"},
		{name: "an app already named with [bot]", author: `{"__typename":"Bot","login":"x[bot]"}`, want: "x[bot]"},
		{name: "an app named with [BOT]", author: `{"__typename":"Bot","login":"x[BOT]"}`, want: "x[BOT]"},
		{name: "a user named like an app", author: `{"__typename":"User","login":"coderabbitai"}`, want: "coderabbitai"},
		{name: "a deleted account", author: `null`, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a fake GitHub whose one thread has a comment by the author as GraphQL names it
			fake := &pullGitHub{answer: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
				`"pageInfo":{"hasNextPage":false},"nodes":[{"id":"PRRT_1","path":"x.go","line":4,` +
				`"comments":{"nodes":[{"id":"C1","author":` + tt.author + `,"body":"Rename."}]}}]}}}}}`}
			client := newPullClient(t, fake)

			// When reading PR #12's review threads
			threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)
			// Then the comment's author is the login REST gives
			if err != nil {
				t.Fatal(err)
			}
			if len(threads) != 1 || len(threads[0].Comments) != 1 {
				t.Fatalf("threads = %+v, want one thread with one comment", threads)
			}
			if got := threads[0].Comments[0].Author; got != tt.want {
				t.Errorf("author = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReviewThreads_ReadsTheFirstAndTheLastCommentsOfAThreadOfMoreThan100(t *testing.T) {
	// Given a fake GitHub whose thread PRRT_1 has 150 comments, of which it answers the first and the last two
	fake := &pullGitHub{answer: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
		`"pageInfo":{"hasNextPage":false},"nodes":[{"id":"PRRT_1","path":"x.go","line":4,"isResolved":false,` +
		`"firstComment":{"nodes":[{"id":"C1","author":{"__typename":"Bot","login":"coderabbitai"},"body":"Rename."}]},` +
		`"comments":{"totalCount":150,"pageInfo":{"hasPreviousPage":true},"nodes":[` +
		`{"id":"C149","author":{"__typename":"User","login":"alice"},"body":"Still?"},` +
		`{"id":"C150","author":{"__typename":"User","login":"factory-bot"},"body":"Done."}]}}]}}}}}`}
	client := newPullClient(t, fake)

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)
	// Then the thread holds its first comment and its last two, and says 147 between them were skipped
	if err != nil {
		t.Fatal(err)
	}
	want := []github.ReviewThread{{ID: "PRRT_1", Path: "x.go", Line: 4, Skipped: 147, Comments: []github.ReviewComment{
		{ID: "C1", Author: "coderabbitai[bot]", AuthorIsBot: true, Body: "Rename."},
		{ID: "C149", Author: "alice", Body: "Still?"},
		{ID: "C150", Author: "factory-bot", Body: "Done."},
	}}}
	if diff := cmp.Diff(want, threads); diff != "" {
		t.Errorf("threads (-want +got):\n%s", diff)
	}
}

func TestReviewThreads_FailsOnGraphQLErrors(t *testing.T) {
	// Given a fake GitHub whose GraphQL answer is an error
	client := newPullClient(t, &pullGitHub{answer: `{"data":null,"errors":[{"message":"Could not resolve to a PullRequest"}]}`})

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)

	// Then the answer is an error naming the reason and no threads
	if err == nil || !strings.Contains(err.Error(), "Could not resolve to a PullRequest") || threads != nil {
		t.Errorf("ReviewThreads = %+v, %v, want an error naming the GraphQL error", threads, err)
	}
}

// threadsPage is a GraphQL page of review threads, one unresolved thread per id, saying whether a next page follows
// and its cursor.
func threadsPage(hasNext bool, cursor string, resolved bool, ids ...string) string {
	nodes := make([]string, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, `{"id":"`+id+`","path":"x.go","line":1,"isResolved":`+strconv.FormatBool(resolved)+
			`,"comments":{"nodes":[{"author":{"login":"alice"},"body":"`+id+`"}]}}`)
	}
	return `{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":` +
		strconv.FormatBool(hasNext) + `,"endCursor":"` + cursor + `"},"nodes":[` + strings.Join(nodes, ",") + `]}}}}}`
}

func TestReviewThreads_ReadsEveryPageOfThreadsInOrder(t *testing.T) {
	// Given a fake GitHub with a first page of two open threads and a second, after cursor c1, of a resolved one
	fake := &pullGitHub{pages: map[string]pullPage{
		"":   {body: threadsPage(true, "c1", false, "PRRT_1", "PRRT_2")},
		"c1": {body: threadsPage(false, "c2", true, "PRRT_3")},
	}}
	client := newPullClient(t, fake)

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)
	if err != nil {
		t.Fatalf("ReviewThreads: %v", err)
	}

	// Then the threads of both pages come back in order, the resolved one included, the second asked after c1
	ids := make([]string, 0, len(threads))
	for _, th := range threads {
		ids = append(ids, th.ID+":"+strconv.FormatBool(th.Resolved))
	}
	if diff := cmp.Diff([]string{"PRRT_1:false", "PRRT_2:false", "PRRT_3:true"}, ids); diff != "" {
		t.Errorf("threads (-want +got):\n%s", diff)
	}
	if len(fake.requests) != 2 || !strings.Contains(fake.requests[1].Body, `"after":"c1"`) {
		t.Errorf("requests = %+v, want a second one after c1", fake.requests)
	}
}

func TestReviewThreads_AnswersNoThreadsForAPRWithoutAny(t *testing.T) {
	// Given a fake GitHub whose only page of threads holds none
	client := newPullClient(t, &pullGitHub{answer: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
		`"pageInfo":{"hasNextPage":false},"nodes":[]}}}}}`})

	// When reading PR #12's review threads
	threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)

	// Then the answer is an empty list and no error
	if err != nil || threads == nil || len(threads) != 0 {
		t.Errorf("ReviewThreads = %#v, %v, want an empty list", threads, err)
	}
}

func TestReviewThreads_FailsWhenALaterPageFails(t *testing.T) {
	tests := []struct {
		name   string
		second pullPage
		want   string
	}{
		{
			name:   "GraphQL errors",
			second: pullPage{body: `{"data":null,"errors":[{"message":"Something went wrong"}]}`},
			want:   "Something went wrong",
		},
		{
			name:   "HTTP 500",
			second: pullPage{status: http.StatusInternalServerError, body: `{"message":"Server Error"}`},
			want:   "500",
		},
		{
			name:   "a next page without a cursor",
			second: pullPage{body: threadsPage(true, "", false, "PRRT_2")},
			want:   "no cursor",
		},
		{
			name:   "a null list of threads",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{"reviewThreads":null}}}}`},
			want:   "no review threads",
		},
		{
			name:   "no list of threads",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{}}}}`},
			want:   "no review threads",
		},
		{
			name: "a null list of nodes",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
				`"pageInfo":{"hasNextPage":false},"nodes":null}}}}}`},
			want: "no nodes",
		},
		{
			name: "no list of nodes",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
				`"pageInfo":{"hasNextPage":false}}}}}}`},
			want: "no nodes",
		},
		{
			name:   "no page info",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`},
			want:   "whether more review threads follow",
		},
		{
			name: "no hasNextPage",
			second: pullPage{body: `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
				`"pageInfo":{"endCursor":"c2"},"nodes":[]}}}}}`},
			want: "whether more review threads follow",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a fake GitHub whose first page of threads is good and whose second is the case's
			client := newPullClient(t, &pullGitHub{pages: map[string]pullPage{
				"":   {body: threadsPage(true, "c1", false, "PRRT_1")},
				"c1": tt.second,
			}})

			// When reading PR #12's review threads
			threads, err := client.ReviewThreads(t.Context(), "acme/widgets", 12)

			// Then the answer is an error naming the reason and the page, and no threads
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "page 2") ||
				threads != nil {
				t.Errorf("ReviewThreads = %+v, %v, want an error on page 2 containing %q", threads, err, tt.want)
			}
		})
	}
}

func TestReplyToReviewThread_PostsTheMutationForTheThreadToGraphQL(t *testing.T) {
	// Given a fake GitHub that answers the reply mutation
	fake := &pullGitHub{answer: `{"data":{"addPullRequestReviewThreadReply":{"comment":{"id":"C9"}}}}`}
	client := newPullClient(t, fake)

	// When replying "Fixed." in thread PRRT_1
	err := client.ReplyToReviewThread(t.Context(), "PRRT_1", "Fixed.")
	// Then one POST to /graphql sends addPullRequestReviewThreadReply with the thread and the body
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost || fake.requests[0].Path != "/graphql" {
		t.Fatalf("requests = %+v, want one POST /graphql", fake.requests)
	}
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &body); err != nil {
		t.Fatalf("body %q: %v", fake.requests[0].Body, err)
	}
	if !strings.Contains(body.Query, "addPullRequestReviewThreadReply") {
		t.Errorf("query = %q, want the addPullRequestReviewThreadReply mutation", body.Query)
	}
	if diff := cmp.Diff(map[string]any{"thread": "PRRT_1", "body": "Fixed."}, body.Variables); diff != "" {
		t.Errorf("variables (-want +got):\n%s", diff)
	}
}

func TestReplyToReviewThread_FailsOnGraphQLErrors(t *testing.T) {
	// Given a fake GitHub whose GraphQL answer is an error
	fake := &pullGitHub{answer: `{"data":null,"errors":[{"message":"Could not resolve to a node"}]}`}
	client := newPullClient(t, fake)

	// When replying in thread PRRT_9
	err := client.ReplyToReviewThread(t.Context(), "PRRT_9", "Fixed.")

	// Then the answer is an error naming GitHub's message
	if err == nil || !strings.Contains(err.Error(), "Could not resolve to a node") {
		t.Errorf("ReplyToReviewThread = %v, want an error containing GitHub's message", err)
	}
}

func TestResolveReviewThread_PostsTheMutationForTheThreadToGraphQL(t *testing.T) {
	// Given a fake GitHub that answers the resolve mutation
	fake := &pullGitHub{answer: `{"data":{"resolveReviewThread":{"thread":{"id":"PRRT_1","isResolved":true}}}}`}
	client := newPullClient(t, fake)

	// When resolving thread PRRT_1
	err := client.ResolveReviewThread(t.Context(), "PRRT_1")
	// Then one POST to /graphql sends resolveReviewThread with the thread
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost || fake.requests[0].Path != "/graphql" {
		t.Fatalf("requests = %+v, want one POST /graphql", fake.requests)
	}
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &body); err != nil {
		t.Fatalf("body %q: %v", fake.requests[0].Body, err)
	}
	if !strings.Contains(body.Query, "resolveReviewThread") {
		t.Errorf("query = %q, want the resolveReviewThread mutation", body.Query)
	}
	if diff := cmp.Diff(map[string]any{"thread": "PRRT_1"}, body.Variables); diff != "" {
		t.Errorf("variables (-want +got):\n%s", diff)
	}
}

func TestResolveReviewThread_FailsOnGraphQLErrors(t *testing.T) {
	// Given a fake GitHub whose GraphQL answer is an error
	fake := &pullGitHub{answer: `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`}
	client := newPullClient(t, fake)

	// When resolving thread PRRT_9
	err := client.ResolveReviewThread(t.Context(), "PRRT_9")

	// Then the answer is an error naming GitHub's message
	if err == nil || !strings.Contains(err.Error(), "Resource not accessible by integration") {
		t.Errorf("ResolveReviewThread = %v, want an error containing GitHub's message", err)
	}
}

func TestReviews_AnswersEachReviewsAuthorStateCommitAndTimeAcrossPages(t *testing.T) {
	// Given a fake GitHub with one review of PR #12 on page 1 and one by a deleted account on page 2
	mux := http.NewServeMux()
	var queries []string
	mux.HandleFunc("GET /repos/acme/widgets/pulls/12/reviews", func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"user":{"login":"alice"},"state":"APPROVED","commit_id":"abc123",` +
				`"submitted_at":"2026-12-01T10:00:00Z"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"user":null,"state":"COMMENTED","commit_id":"def456",` +
			`"submitted_at":"2026-12-02T10:00:00Z"}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the reviews of PR #12
	reviews, err := client.Reviews(t.Context(), "acme/widgets", 12)
	// Then both pages were asked for 100 reviews each and both reviews are answered in order
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"per_page=100", "per_page=100&page=2"}, queries); diff != "" {
		t.Errorf("queries (-want +got):\n%s", diff)
	}
	want := []github.Review{
		{Author: "alice", State: "APPROVED", CommitID: "abc123", SubmittedAt: "2026-12-01T10:00:00Z"},
		{State: "COMMENTED", CommitID: "def456", SubmittedAt: "2026-12-02T10:00:00Z"},
	}
	if diff := cmp.Diff(want, reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestReviews_AnswersEachReviewsIDBodyAndURL(t *testing.T) {
	// Given a fake GitHub with review 80 of PR #12
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/12/reviews", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":80,"user":{"login":"alice"},"body":"Fine.","state":"APPROVED",` +
			`"html_url":"https://github.com/acme/widgets/pull/12#pullrequestreview-80","commit_id":"abc123"}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the reviews of PR #12
	reviews, err := client.Reviews(t.Context(), "acme/widgets", 12)
	// Then the review carries its id, body and URL
	if err != nil {
		t.Fatal(err)
	}
	want := []github.Review{{
		ID: 80, Author: "alice", Body: "Fine.", URL: "https://github.com/acme/widgets/pull/12#pullrequestreview-80",
		State: "APPROVED", CommitID: "abc123",
	}}
	if diff := cmp.Diff(want, reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestCreateReview_PostsTheReviewOnTheCommitWithItsCommentsOnTheNewSide(t *testing.T) {
	// Given a fake GitHub that takes a review of PR #12 as review 80
	mux := http.NewServeMux()
	var bodies []string
	mux.HandleFunc("POST /repos/acme/widgets/pulls/12/reviews", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":80,"html_url":"https://github.com/acme/widgets/pull/12#pullrequestreview-80"}`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When requesting changes on abc123 with one comment on made.txt line 3
	review, err := client.CreateReview(t.Context(), "acme/widgets", 12, "abc123", "REQUEST_CHANGES", "Fix it.",
		[]github.ReviewLineComment{{Path: "made.txt", Line: 3, Body: "Rename this."}})
	// Then one review is posted on abc123 with the comment on the RIGHT side, and GitHub's id and URL are answered
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 {
		t.Fatalf("posted %d reviews, want 1", len(bodies))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(bodies[0]), &got); err != nil {
		t.Fatalf("review body %s: %v", bodies[0], err)
	}
	want := map[string]any{
		"commit_id": "abc123", "event": "REQUEST_CHANGES", "body": "Fix it.",
		"comments": []any{map[string]any{"path": "made.txt", "line": 3.0, "side": "RIGHT", "body": "Rename this."}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("review body (-want +got):\n%s", diff)
	}
	wantReview := github.CreatedReview{ID: 80, URL: "https://github.com/acme/widgets/pull/12#pullrequestreview-80"}
	if diff := cmp.Diff(wantReview, review); diff != "" {
		t.Errorf("review (-want +got):\n%s", diff)
	}
}

func TestCreateReview_IsAnErrorNamingThePRWhenGitHubRefusesIt(t *testing.T) {
	// Given a fake GitHub that answers 422 to a review of PR #12
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos/acme/widgets/pulls/12/reviews", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Validation Failed"}`, http.StatusUnprocessableEntity)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When approving abc123
	_, err := client.CreateReview(t.Context(), "acme/widgets", 12, "abc123", "APPROVE", "Good.", nil)

	// Then the error names the PR and wraps GitHub's status
	var status *github.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "#12") {
		t.Errorf("err = %v, want a 422 StatusError naming #12", err)
	}
}

func TestPullRequestFiles_AnswersEachFilesNameAndOldNameAcrossPages(t *testing.T) {
	// Given a fake GitHub with one changed file of PR #12 on page 1 and one renamed file on page 2
	mux := http.NewServeMux()
	var queries []string
	mux.HandleFunc("GET /repos/acme/widgets/pulls/12/files", func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"filename":"main.go","status":"modified"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"filename":"docs/new.md","previous_filename":"docs/old.md","status":"renamed"}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the files of PR #12
	files, err := client.PullRequestFiles(t.Context(), "acme/widgets", 12)
	// Then both pages were asked for 100 files each and both files are answered in order with the rename's old name
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"per_page=100", "per_page=100&page=2"}, queries); diff != "" {
		t.Errorf("queries (-want +got):\n%s", diff)
	}
	want := []github.PullRequestFile{
		{Filename: "main.go"},
		{Filename: "docs/new.md", PreviousFilename: "docs/old.md"},
	}
	if diff := cmp.Diff(want, files); diff != "" {
		t.Errorf("files (-want +got):\n%s", diff)
	}
}

// mergeAnswerGitHub records each request and answers it with status and body.
type mergeAnswerGitHub struct {
	status   int
	body     string
	requests []pullRequest
}

func (f *mergeAnswerGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, pullRequest{Method: r.Method, Path: r.URL.Path, Body: string(body)})
	w.WriteHeader(f.status)
	_, _ = w.Write([]byte(f.body))
}

func TestMergePullRequest_PutsASquashPinnedToTheSHAAndAnswersMerged(t *testing.T) {
	// Given a fake GitHub that merges
	fake := &mergeAnswerGitHub{status: http.StatusOK, body: `{"sha":"m1","merged":true,"message":"Pull Request successfully merged"}`}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When merging PR #5 pinned to abc
	answer, err := client.MergePullRequest(t.Context(), "acme/widgets", 5, "abc")
	// Then one PUT to the PR's merge carries the squash method and the sha, and the answer is merged
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPut ||
		fake.requests[0].Path != "/repos/acme/widgets/pulls/5/merge" {
		t.Fatalf("requests = %+v, want one PUT to /repos/acme/widgets/pulls/5/merge", fake.requests)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &sent); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"merge_method": "squash", "sha": "abc"}, sent); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
	if !answer.Merged {
		t.Errorf("answer = %+v, want merged", answer)
	}
}

func TestMergePullRequest_AnswersARefusalWithGitHubsStatusAndMessage(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   github.MergeAnswer
	}{
		{
			"base modified", http.StatusMethodNotAllowed, `{"message":"Base branch was modified. Review and try the merge again."}`,
			github.MergeAnswer{Status: 405, Message: "Base branch was modified. Review and try the merge again."},
		},
		{
			"head moved", http.StatusConflict, `{"message":"Head branch was modified. Review and try the merge again."}`,
			github.MergeAnswer{Status: 409, Message: "Head branch was modified. Review and try the merge again."},
		},
		{"no JSON", http.StatusBadGateway, "bad gateway", github.MergeAnswer{Status: 502, Message: "bad gateway"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a fake GitHub that refuses the merge with the case's status and body
			fake := &mergeAnswerGitHub{status: tt.status, body: tt.body}
			server := httptest.NewServer(fake)
			t.Cleanup(server.Close)
			client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

			// When merging PR #5
			answer, err := client.MergePullRequest(t.Context(), "acme/widgets", 5, "abc")
			// Then the answer, not an error, is unmerged with GitHub's status and message
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, answer); diff != "" {
				t.Errorf("answer (-want +got):\n%s", diff)
			}
		})
	}
}

func TestListOpenPullRequests_AsksForOpenPRsAndAnswersEveryPRAcrossPages(t *testing.T) {
	// Given a fake GitHub with open PR #4 on page 1 and open PR #9 on page 2
	mux := http.NewServeMux()
	var queries []string
	mux.HandleFunc("GET /repos/acme/widgets/pulls", func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?per_page=100&state=open&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[{"number":4,"html_url":"https://github.com/acme/widgets/pull/4","state":"open",` +
				`"head":{"ref":"factory-edit/core-1","sha":"abc"}}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"number":9,"html_url":"https://github.com/acme/widgets/pull/9","state":"open",` +
			`"head":{"ref":"schematicx/G-2-x","sha":"def"}}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When listing the open PRs of acme/widgets
	pulls, err := client.ListOpenPullRequests(t.Context(), "acme/widgets")
	// Then both pages were asked for 100 open PRs and both PRs are answered in order with their head branch
	if err != nil {
		t.Fatal(err)
	}
	wantQueries := []string{"per_page=100&state=open", "per_page=100&state=open&page=2"}
	if diff := cmp.Diff(wantQueries, queries); diff != "" {
		t.Errorf("queries (-want +got):\n%s", diff)
	}
	want := []github.PullRequest{
		{
			Number: 4, URL: "https://github.com/acme/widgets/pull/4", State: "open", HeadRef: "factory-edit/core-1",
			HeadSHA: "abc",
		},
		{
			Number: 9, URL: "https://github.com/acme/widgets/pull/9", State: "open", HeadRef: "schematicx/G-2-x",
			HeadSHA: "def",
		},
	}
	if diff := cmp.Diff(want, pulls); diff != "" {
		t.Errorf("PRs (-want +got):\n%s", diff)
	}
}

func TestPullRequest_AnswersTheTitleAndChangedLines(t *testing.T) {
	// Given a fake GitHub with PR #12 titled Fix crash, adding 214 lines and deleting 38
	fake := &pullGitHub{answer: `{"number":12,"title":"Fix crash","additions":214,"deletions":38}`}
	client := newPullClient(t, fake)

	// When reading PR #12
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 12)
	// Then the answer has the title and both line counts
	if err != nil {
		t.Fatal(err)
	}
	additions, deletions := 214, 38
	want := github.PullRequest{Number: 12, Title: "Fix crash", Additions: &additions, Deletions: &deletions}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestPullRequest_AnswersGitHubsTestMergeCommit(t *testing.T) {
	// Given a fake GitHub with PR #12 whose test merge with its base is commit m9
	fake := &pullGitHub{answer: `{"number":12,"merge_commit_sha":"m9"}`}
	client := newPullClient(t, fake)

	// When reading PR #12
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 12)
	// Then the answer has the test merge commit
	if err != nil {
		t.Fatal(err)
	}
	if pr.MergeCommitSHA != "m9" {
		t.Errorf("MergeCommitSHA = %q, want m9", pr.MergeCommitSHA)
	}
}

func TestFindPullRequest_AnswersNoChangedLinesWhenGitHubsListLeavesThemOut(t *testing.T) {
	// Given a fake GitHub whose pulls list gives PR #3 with its title and no line counts, as the list API does
	fake := &pullGitHub{answer: `[{"number":3,"title":"Fix crash"}]`}
	client := newPullClient(t, fake)

	// When finding the branch's PR
	pr, err := client.FindPullRequest(t.Context(), "acme/widgets", "acme", "schematicx/G-1-x")
	// Then it has the title and no line counts
	if err != nil {
		t.Fatal(err)
	}
	want := &github.PullRequest{Number: 3, Title: "Fix crash"}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestPullRequest_AnswersTheAuthorAndTheRequestedUsersWithoutTeams(t *testing.T) {
	// Given a fake GitHub with PR #12 opened by alice, asking bob and the app coderabbitai for a review, and a team
	fake := &pullGitHub{answer: `{"number":12,` +
		`"user":{"login":"alice","avatar_url":"https://avatars.example.com/a","type":"User"},` +
		`"requested_reviewers":[{"login":"bob","avatar_url":"https://avatars.example.com/b","type":"User"},` +
		`{"login":"coderabbitai[bot]","avatar_url":"https://avatars.example.com/c","type":"Bot"}],` +
		`"requested_teams":[{"slug":"core"}]}`}
	client := newPullClient(t, fake)

	// When reading PR #12
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 12)
	// Then the author and both requested users come with their avatars, the app as a bot, and no team
	if err != nil {
		t.Fatal(err)
	}
	want := github.PullRequest{
		Number: 12,
		Author: github.User{Login: "alice", AvatarURL: "https://avatars.example.com/a"},
		RequestedReviewers: []github.User{
			{Login: "bob", AvatarURL: "https://avatars.example.com/b"},
			{Login: "coderabbitai[bot]", AvatarURL: "https://avatars.example.com/c", IsBot: true},
		},
	}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestReviews_AnswersEachAuthorsAvatarAndWhetherItIsABot(t *testing.T) {
	// Given a fake GitHub with a review of PR #12 by alice and one by the app coderabbitai
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/12/reviews", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[` +
			`{"user":{"login":"alice","avatar_url":"https://avatars.example.com/a","type":"User"},"state":"APPROVED"},` +
			`{"user":{"login":"coderabbitai[bot]","avatar_url":"https://avatars.example.com/c","type":"Bot"},` +
			`"state":"COMMENTED"}]`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the reviews of PR #12
	reviews, err := client.Reviews(t.Context(), "acme/widgets", 12)
	// Then each review carries its author's avatar, and the app's says it is a bot
	if err != nil {
		t.Fatal(err)
	}
	want := []github.Review{
		{Author: "alice", AuthorAvatarURL: "https://avatars.example.com/a", State: "APPROVED"},
		{
			Author: "coderabbitai[bot]", AuthorAvatarURL: "https://avatars.example.com/c", AuthorIsBot: true,
			State: "COMMENTED",
		},
	}
	if diff := cmp.Diff(want, reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestUpdatePullRequestBranch_PutsTheExpectedHeadAndAnswersAccepted(t *testing.T) {
	// Given a fake GitHub that accepts the update
	fake := &mergeAnswerGitHub{status: http.StatusAccepted, body: `{"message":"Updating pull request branch.","url":"u"}`}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When updating PR #5's branch pinned to abc
	answer, err := client.UpdatePullRequestBranch(t.Context(), "acme/widgets", 5, "abc")
	// Then one PUT to the PR's update-branch carries the expected head, and the answer is 202 with GitHub's message
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPut ||
		fake.requests[0].Path != "/repos/acme/widgets/pulls/5/update-branch" {
		t.Fatalf("requests = %+v, want one PUT to /repos/acme/widgets/pulls/5/update-branch", fake.requests)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(fake.requests[0].Body), &sent); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"expected_head_sha": "abc"}, sent); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
	want := github.UpdateAnswer{Status: http.StatusAccepted, Message: "Updating pull request branch."}
	if diff := cmp.Diff(want, answer); diff != "" {
		t.Errorf("answer (-want +got):\n%s", diff)
	}
}

func TestUpdatePullRequestBranch_AnswersARefusalWithGitHubsStatusAndMessage(t *testing.T) {
	// Given a fake GitHub that refuses the update as the head moved
	fake := &mergeAnswerGitHub{
		status: http.StatusUnprocessableEntity, body: `{"message":"expected head sha didn't match current head ref."}`,
	}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When updating PR #5's branch
	answer, err := client.UpdatePullRequestBranch(t.Context(), "acme/widgets", 5, "abc")
	// Then the answer, not an error, is GitHub's status and message
	if err != nil {
		t.Fatal(err)
	}
	want := github.UpdateAnswer{Status: 422, Message: "expected head sha didn't match current head ref."}
	if diff := cmp.Diff(want, answer); diff != "" {
		t.Errorf("answer (-want +got):\n%s", diff)
	}
}
