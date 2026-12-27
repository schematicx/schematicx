package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// countingGitHub is a fake GitHub that answers every request 404 and counts them.
type countingGitHub struct{ requests atomic.Int64 }

func (g *countingGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.requests.Add(1)
	http.NotFound(w, r)
}

// withPRReviews is G-1 with PR #12 and, unless reviews is nil, reviews stored as its reviewers, served by a router
// whose work items and runner both read a counting fake GitHub.
func withPRReviews(t *testing.T, reviews []factory.PullRequestReview) (fixture, *countingGitHub) {
	t.Helper()
	gh := &countingGitHub{}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	pulls := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}
	workItems := testWorkItems
	workItems.Pulls = pulls
	f := newServerWith(t, workItems)
	f.runner.Pulls = pulls
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	if reviews != nil {
		if _, err := f.store.SetPullRequestReviews(t.Context(), runID, reviews, false); err != nil {
			t.Fatalf("set PR reviews: %v", err)
		}
	}
	return f, gh
}

// pullRequestFields are the JSON fields of G-1's one pullRequests entry in the detail and in the list.
func pullRequestFields(t *testing.T, f fixture) (detail, list map[string]json.RawMessage) {
	t.Helper()
	code, body := getAuthed(t, f, "/api/work-items/G-1")
	listCode, listBody := getWorkItems(t, f)
	if code != http.StatusOK || listCode != http.StatusOK {
		t.Fatalf("GET detail = %d %q, list = %d %q, want 200s", code, body, listCode, listBody)
	}
	var d struct {
		PullRequests []map[string]json.RawMessage `json:"pullRequests"`
	}
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	var l struct {
		Items []struct {
			PullRequests []map[string]json.RawMessage `json:"pullRequests"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(listBody), &l); err != nil {
		t.Fatalf("decode %q: %v", listBody, err)
	}
	if len(d.PullRequests) != 1 || len(l.Items) != 1 || len(l.Items[0].PullRequests) != 1 {
		t.Fatalf("detail %q, list %q; want one pull request in each", body, listBody)
	}
	return d.PullRequests[0], l.Items[0].PullRequests[0]
}

func TestWorkItems_SendTheStoredReviewersOnThePullRequestWithoutAskingGitHub(t *testing.T) {
	t.Parallel()

	// Given G-1's PR #12 with bob's approval and an open request of the app coderabbitai stored
	f, gh := withPRReviews(t, []factory.PullRequestReview{
		{
			Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved,
			Avatar: "https://avatars.example.com/b", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		},
		{Login: "coderabbitai[bot]", Name: "coderabbitai", Kind: factory.ReviewerApp, State: factory.ReviewRequested},
	})

	// When getting G-1 and the work items list
	detail, list := pullRequestFields(t, f)

	// Then both send the two reviewers, bob with his avatar and the approval's time in ms, the request without either,
	// and GitHub was not asked
	want := []map[string]any{
		{
			"login": "bob", "name": "bob", "kind": "person", "state": "approved",
			"avatar": "https://avatars.example.com/b", "at": float64(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).UnixMilli()),
		},
		{"login": "coderabbitai[bot]", "name": "coderabbitai", "kind": "app", "state": "requested"},
	}
	for name, fields := range map[string]map[string]json.RawMessage{"detail": detail, "list": list} {
		var got []map[string]any
		if err := json.Unmarshal(fields["reviews"], &got); err != nil {
			t.Fatalf("%s reviews %s: %v", name, fields["reviews"], err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s reviews (-want +got):\n%s", name, diff)
		}
	}
	if n := gh.requests.Load(); n != 0 {
		t.Errorf("GitHub requests = %d, want none", n)
	}
}

func TestWorkItems_LeaveOutReviewsUntilReadAndWithoutReviewers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		reviews []factory.PullRequestReview
	}{
		{name: "never read"},
		{name: "read without reviewers", reviews: []factory.PullRequestReview{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1's PR #12 whose reviewers were never read, or read as none
			f, _ := withPRReviews(t, tt.reviews)

			// When getting G-1 and the work items list
			detail, list := pullRequestFields(t, f)

			// Then neither pull request entry has a reviews key
			if reviews, ok := detail["reviews"]; ok {
				t.Errorf("detail reviews = %s, want no reviews key", reviews)
			}
			if reviews, ok := list["reviews"]; ok {
				t.Errorf("list reviews = %s, want no reviews key", reviews)
			}
		})
	}
}
