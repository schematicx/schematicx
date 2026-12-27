package github_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

// routedGitHub answers each request whose path and raw query match a key of routes with its body, any other with a
// 404, and records each request with its Accept header in Body.
type routedGitHub struct {
	routes   map[string]string
	requests []pullRequest
}

func (f *routedGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, pullRequest{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: r.Header.Get("Accept"),
	})
	key := r.URL.Path
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	body, ok := f.routes[key]
	if !ok {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	_, _ = w.Write([]byte(body))
}

func newRoutedClient(t *testing.T, fake *routedGitHub) *github.Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
}

func TestPullRequest_AnswersTheHeadBranchDraftAndMergeability(t *testing.T) {
	// Given a fake GitHub whose PR #5 is an open draft from schematicx/G-1-x, mergeable and clean
	client := newRoutedClient(t, &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/pulls/5": `{"number":5,"html_url":"https://github.com/acme/widgets/pull/5","state":"open",` +
			`"merged_at":null,"draft":true,"mergeable":true,"mergeable_state":"clean",` +
			`"head":{"sha":"abc","ref":"schematicx/G-1-x"}}`,
	}})

	// When reading PR #5
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 5)
	// Then it carries the head branch, the draft flag and the mergeability
	if err != nil {
		t.Fatal(err)
	}
	mergeable := true
	want := github.PullRequest{
		Number: 5, URL: "https://github.com/acme/widgets/pull/5", State: "open", HeadSHA: "abc",
		HeadRef: "schematicx/G-1-x", Draft: true, Mergeable: &mergeable, MergeableState: "clean",
	}
	if diff := cmp.Diff(want, pr); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestPullRequest_LeavesMergeableUnsetWhileGitHubHasNotWorkedItOut(t *testing.T) {
	// Given a fake GitHub whose PR #5 has a null mergeable
	client := newRoutedClient(t, &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/pulls/5": `{"number":5,"state":"open","mergeable":null,"mergeable_state":"unknown"}`,
	}})

	// When reading PR #5
	pr, err := client.PullRequest(t.Context(), "acme/widgets", 5)
	// Then its mergeable is unset
	if err != nil {
		t.Fatal(err)
	}
	if pr.Mergeable != nil {
		t.Errorf("mergeable = %v, want unset", *pr.Mergeable)
	}
}

func TestPullRequest_IsErrNoSuchPullRequestWhenGitHubAnswers404(t *testing.T) {
	// Given a fake GitHub without PR #5
	client := newRoutedClient(t, &routedGitHub{})

	// When reading PR #5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then the error is ErrNoSuchPullRequest
	if !errors.Is(err, github.ErrNoSuchPullRequest) {
		t.Errorf("error = %v, want ErrNoSuchPullRequest", err)
	}
}

func TestPullRequest_IsNotErrNoSuchPullRequestOnAnotherFailure(t *testing.T) {
	// Given a fake GitHub that fails with a 500
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading PR #5
	_, err := client.PullRequest(t.Context(), "acme/widgets", 5)

	// Then it fails, but not as a missing PR
	if err == nil || errors.Is(err, github.ErrNoSuchPullRequest) {
		t.Errorf("error = %v, want a failure other than ErrNoSuchPullRequest", err)
	}
}

func TestDefaultBranch_AnswersTheRepositorysDefaultBranch(t *testing.T) {
	// Given a fake GitHub whose acme/widgets has the default branch trunk
	client := newRoutedClient(t, &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets": `{"full_name":"acme/widgets","default_branch":"trunk"}`,
	}})

	// When reading the default branch
	branch, err := client.DefaultBranch(t.Context(), "acme/widgets")
	// Then it is trunk
	if err != nil || branch != "trunk" {
		t.Errorf("DefaultBranch = %q, %v; want trunk", branch, err)
	}
}

func TestFileAt_AsksForTheRawFileAtTheRefAndAnswersItsContent(t *testing.T) {
	// Given a fake GitHub whose trunk holds .factory/repo.yaml
	fake := &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/contents/.factory/repo.yaml?ref=trunk": "merge: factory\n",
	}}
	client := newRoutedClient(t, fake)

	// When reading the file at trunk
	content, found, err := client.FileAt(t.Context(), "acme/widgets", ".factory/repo.yaml", "trunk")
	// Then it is found with its content, asked for in the raw media type
	if err != nil || !found || content != "merge: factory\n" {
		t.Errorf("FileAt = %q, %t, %v; want the file's content", content, found, err)
	}
	want := []pullRequest{{
		Method: http.MethodGet, Path: "/repos/acme/widgets/contents/.factory/repo.yaml", Query: "ref=trunk",
		Body: "application/vnd.github.raw+json",
	}}
	if diff := cmp.Diff(want, fake.requests); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
}

func TestFileAt_AnswersAJSONShapedFileAsGitHubSentIt(t *testing.T) {
	// Given a fake GitHub whose trunk holds a JSON-shaped .factory/repo.yaml with spacing, a repeated key and an escape,
	// read with a token long enough to be redacted
	const file = "{ \"merge\": \"factory\",\n  \"merge\": \"\\u0066actory\" }\n"
	server := httptest.NewServer(&routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/contents/.factory/repo.yaml?ref=trunk": file,
	}})
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("long-token-3f9a1c")}

	// When reading the file at trunk
	content, found, err := client.FileAt(t.Context(), "acme/widgets", ".factory/repo.yaml", "trunk")

	// Then its content is the bytes GitHub sent
	if err != nil || !found {
		t.Fatalf("FileAt = %t, %v; want the file", found, err)
	}
	if diff := cmp.Diff(file, content); diff != "" {
		t.Errorf("content (-want +got):\n%s", diff)
	}
}

func TestFileAt_AnswersNotFoundWhenTheRefHasNoSuchFile(t *testing.T) {
	// Given a fake GitHub without the file
	client := newRoutedClient(t, &routedGitHub{})

	// When reading .factory/repo.yaml at trunk
	content, found, err := client.FileAt(t.Context(), "acme/widgets", ".factory/repo.yaml", "trunk")

	// Then it is not found, without an error
	if err != nil || found || content != "" {
		t.Errorf("FileAt = %q, %t, %v; want not found", content, found, err)
	}
}

func TestCommitTree_AnswersTheTreeOfTheCommit(t *testing.T) {
	// Given a fake GitHub whose commit abc123 of acme/widgets has tree t456
	client := newRoutedClient(t, &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/git/commits/abc123": `{"sha":"abc123","tree":{"sha":"t456"}}`,
	}})

	// When reading the tree of abc123
	tree, err := client.CommitTree(t.Context(), "acme/widgets", "abc123")
	// Then it is t456
	if err != nil {
		t.Fatal(err)
	}
	if tree != "t456" {
		t.Errorf("tree = %q, want t456", tree)
	}
}

func TestCommitTree_FailsForACommitGitHubDoesNotHave(t *testing.T) {
	// Given a fake GitHub without commit abc123
	client := newRoutedClient(t, &routedGitHub{})

	// When reading the tree of abc123
	_, err := client.CommitTree(t.Context(), "acme/widgets", "abc123")

	// Then it fails with GitHub's 404
	var status *github.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		t.Errorf("err = %v, want a 404 StatusError", err)
	}
}

func TestCommitParents_AnswersTheParentsOfTheCommitInOrder(t *testing.T) {
	// Given a fake GitHub whose merge commit m1 of acme/widgets has parents abc and base1
	client := newRoutedClient(t, &routedGitHub{routes: map[string]string{
		"/repos/acme/widgets/git/commits/m1": `{"sha":"m1","tree":{"sha":"t1"},"parents":[{"sha":"abc"},{"sha":"base1"}]}`,
	}})

	// When reading the parents of m1
	parents, err := client.CommitParents(t.Context(), "acme/widgets", "m1")
	// Then they are abc and base1, in that order
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"abc", "base1"}, parents); diff != "" {
		t.Errorf("parents (-want +got):\n%s", diff)
	}
}
