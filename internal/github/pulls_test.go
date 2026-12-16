package github_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

type pullRequest struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// pullGitHub records each request and answers it with answer.
type pullGitHub struct {
	answer   string
	requests []pullRequest
}

func (f *pullGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, pullRequest{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body),
	})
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
	want := &github.PullRequest{Number: 3, URL: "https://github.com/acme/widgets/pull/3", State: "closed", Merged: true}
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
