package github_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
)

// subIssueGitHub records each request and answers it with answer and link as the Link header.
type subIssueGitHub struct {
	answer   string
	link     string
	requests []labelRequest
	rawQuery string
}

func (f *subIssueGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.requests = append(f.requests, labelRequest{Method: r.Method, Path: r.URL.EscapedPath(), Body: string(body)})
	f.rawQuery = r.URL.RawQuery
	if f.link != "" {
		w.Header().Set("Link", f.link)
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(f.answer))
}

func newSubIssueClient(t *testing.T, fake *subIssueGitHub) *github.Client {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}
}

func jsonBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m
}

func TestCreateIssue_PostsTitleAndBodyAndAnswersNumberAndID(t *testing.T) {
	// Given a fake GitHub answering a created issue #12 with id 9012
	fake := &subIssueGitHub{answer: `{"number":12,"id":9012,"title":"Add the label"}`}
	client := newSubIssueClient(t, fake)

	// When creating an issue in acme/widgets
	got, err := client.CreateIssue(t.Context(), "acme/widgets", "Add the label", "## Why\nBecause.")
	// Then it posts title and body to the repo's issues and answers the number and id
	if err != nil {
		t.Fatal(err)
	}
	if got != (github.CreatedIssue{Number: 12, ID: 9012}) {
		t.Errorf("CreateIssue = %+v, want #12 id 9012", got)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost ||
		fake.requests[0].Path != "/repos/acme/widgets/issues" {
		t.Fatalf("requests = %v, want one POST /repos/acme/widgets/issues", fake.requests)
	}
	want := map[string]any{"title": "Add the label", "body": "## Why\nBecause."}
	if diff := cmp.Diff(want, jsonBody(t, fake.requests[0].Body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestAddBlockedBy_PostsTheBlockersIDToTheIssuesDependencies(t *testing.T) {
	// Given a fake GitHub
	fake := &subIssueGitHub{answer: `{}`}
	client := newSubIssueClient(t, fake)

	// When marking acme/widgets#14 blocked by issue id 9012
	err := client.AddBlockedBy(t.Context(), "acme/widgets", 14, 9012)
	// Then it posts the id to #14's blocked_by dependencies
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost ||
		fake.requests[0].Path != "/repos/acme/widgets/issues/14/dependencies/blocked_by" {
		t.Fatalf("requests = %v, want one POST to #14's blocked_by", fake.requests)
	}
	if diff := cmp.Diff(map[string]any{"issue_id": float64(9012)}, jsonBody(t, fake.requests[0].Body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestAddSubIssue_PostsTheChildsIDToTheParentsSubIssues(t *testing.T) {
	// Given a fake GitHub
	fake := &subIssueGitHub{answer: `{}`}
	client := newSubIssueClient(t, fake)

	// When adding issue id 9012 as a sub-issue of acme/widgets#7
	err := client.AddSubIssue(t.Context(), "acme/widgets", 7, 9012)
	// Then it posts the id to #7's sub_issues
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost ||
		fake.requests[0].Path != "/repos/acme/widgets/issues/7/sub_issues" {
		t.Fatalf("requests = %v, want one POST to #7's sub_issues", fake.requests)
	}
	if diff := cmp.Diff(map[string]any{"sub_issue_id": float64(9012)}, jsonBody(t, fake.requests[0].Body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestListSubIssues_AnswersTheSubIssuesInGitHubsOrder(t *testing.T) {
	// Given a fake GitHub listing two sub-issues of #7, the first in acme/other, the second, with no repository_url,
	// closed as not planned
	fake := &subIssueGitHub{answer: `[` +
		`{"number":14,"id":9014,"title":"B","body":"b","state":"open","state_reason":null,"labels":[{"name":"x"}],` +
		`"repository_url":"https://api.github.com/repos/acme/other"},` +
		`{"number":12,"id":9012,"title":"A","body":"a","state":"closed","state_reason":"not_planned","labels":[]}]`}
	client := newSubIssueClient(t, fake)

	// When listing #7's sub-issues
	got, err := client.ListSubIssues(t.Context(), "acme/widgets", 7)
	// Then both come back in GitHub's order with their fields and repo, read with one GET of up to 100
	if err != nil {
		t.Fatal(err)
	}
	want := []github.SubIssue{
		{Number: 14, ID: 9014, Repo: "acme/other", Title: "B", Body: "b", State: "open", Labels: []string{"x"}},
		{
			Number: 12, ID: 9012, Repo: "acme/widgets", Title: "A", Body: "a", State: "closed", StateReason: "not_planned",
			Labels: []string{},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sub-issues (-want +got):\n%s", diff)
	}
	if fake.requests[0].Method != http.MethodGet || fake.requests[0].Path != "/repos/acme/widgets/issues/7/sub_issues" ||
		fake.rawQuery != "per_page=100" {
		t.Errorf("request = %v ?%s, want GET #7's sub_issues?per_page=100", fake.requests[0], fake.rawQuery)
	}
}

func TestListBlockedBy_AnswersTheBlockersOfTheIssueWithTheirRepos(t *testing.T) {
	// Given a fake GitHub listing two blockers of #9, the first open in acme/other, the second closed with no
	// repository_url
	fake := &subIssueGitHub{answer: `[` +
		`{"number":5,"id":9005,"title":"B","state":"open","labels":[],` +
		`"repository_url":"https://api.github.com/repos/acme/other"},` +
		`{"number":8,"id":9008,"title":"A","state":"closed","state_reason":"completed","labels":[{"name":"x"}]}]`}
	client := newSubIssueClient(t, fake)

	// When listing #9's blockers
	got, err := client.ListBlockedBy(t.Context(), "acme/widgets", 9)
	// Then both come back with their repo and state, read with one GET of #9's blocked_by of up to 100
	if err != nil {
		t.Fatal(err)
	}
	want := []github.SubIssue{
		{Number: 5, ID: 9005, Repo: "acme/other", Title: "B", State: "open", Labels: []string{}},
		{Number: 8, ID: 9008, Repo: "acme/widgets", Title: "A", State: "closed", StateReason: "completed", Labels: []string{"x"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("blockers (-want +got):\n%s", diff)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodGet ||
		fake.requests[0].Path != "/repos/acme/widgets/issues/9/dependencies/blocked_by" || fake.rawQuery != "per_page=100" {
		t.Errorf("requests = %v ?%s, want one GET of #9's dependencies/blocked_by?per_page=100", fake.requests, fake.rawQuery)
	}
}

func TestListSubIssues_FailsWhenThereIsANextPage(t *testing.T) {
	// Given a fake GitHub whose answer links a next page
	fake := &subIssueGitHub{answer: `[]`, link: `<https://api.github.com/x?page=2>; rel="next"`}
	client := newSubIssueClient(t, fake)

	// When listing #7's sub-issues
	_, err := client.ListSubIssues(t.Context(), "acme/widgets", 7)

	// Then it fails with ErrTooManySubIssues
	if !errors.Is(err, github.ErrTooManySubIssues) {
		t.Errorf("ListSubIssues = %v, want ErrTooManySubIssues", err)
	}
}

func TestListBlockedBy_FailsWhenThereIsANextPage(t *testing.T) {
	// Given a fake GitHub whose answer links a next page
	fake := &subIssueGitHub{answer: `[]`, link: `<https://api.github.com/x?page=2>; rel="next"`}
	client := newSubIssueClient(t, fake)

	// When listing #9's blockers
	_, err := client.ListBlockedBy(t.Context(), "acme/widgets", 9)

	// Then it fails with ErrTooManyBlockers
	if !errors.Is(err, github.ErrTooManyBlockers) {
		t.Errorf("ListBlockedBy = %v, want ErrTooManyBlockers", err)
	}
}

func TestCreateComment_PostsTheBodyToTheIssuesComments(t *testing.T) {
	// Given a fake GitHub
	fake := &subIssueGitHub{answer: `{"id":1}`}
	client := newSubIssueClient(t, fake)

	// When commenting on acme/widgets#14
	err := client.CreateComment(t.Context(), "acme/widgets", 14, "Skipped: covered by #12")
	// Then it posts the body to #14's comments
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPost ||
		fake.requests[0].Path != "/repos/acme/widgets/issues/14/comments" {
		t.Fatalf("requests = %v, want one POST to #14's comments", fake.requests)
	}
	if diff := cmp.Diff(map[string]any{"body": "Skipped: covered by #12"}, jsonBody(t, fake.requests[0].Body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestCloseIssue_PatchesTheIssueClosedWithTheReason(t *testing.T) {
	// Given a fake GitHub
	fake := &subIssueGitHub{answer: `{}`}
	client := newSubIssueClient(t, fake)

	// When closing acme/widgets#14 as not planned
	err := client.CloseIssue(t.Context(), "acme/widgets", 14, "not_planned")
	// Then it patches #14 closed with state_reason not_planned
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 || fake.requests[0].Method != http.MethodPatch ||
		fake.requests[0].Path != "/repos/acme/widgets/issues/14" {
		t.Fatalf("requests = %v, want one PATCH /repos/acme/widgets/issues/14", fake.requests)
	}
	want := map[string]any{"state": "closed", "state_reason": "not_planned"}
	if diff := cmp.Diff(want, jsonBody(t, fake.requests[0].Body)); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}
