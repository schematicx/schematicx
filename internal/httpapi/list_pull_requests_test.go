package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

func TestListWorkItems_AnswersEachItemsFactoryAndItsPROnlyWhenItHasOne(t *testing.T) {
	t.Parallel()

	// Given G-1 of factory gizmo with PR #12 stored, and G-2 without a PR
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets",
		Ticket: github.Ticket("acme/gadgets", github.Issue{
			Number: 3, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "No PR", Body: "b",
		Station: "implement", CreatedAt: start.Add(-time.Minute),
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 answers factory gizmo and its PR, and G-2 answers factory gizmo and no pr key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	type shown struct{ ID, Factory, PR string }
	var shownItems []shown
	for _, item := range got.Items {
		shownItems = append(shownItems, shown{
			ID: string(item["id"]), Factory: string(item["factory"]), PR: string(item["pr"]),
		})
	}
	want := []shown{
		{ID: `"G-2"`, Factory: `"gizmo"`},
		{ID: `"G-1"`, Factory: `"gizmo"`, PR: `{"number":12,"url":"https://github.com/acme/widgets/pull/12"}`},
	}
	if diff := cmp.Diff(want, shownItems); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_SendsThePullRequestsTitleAndSize(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 read from GitHub as Fix crash, +214 -38, and G-2 without a PR
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	additions, deletions := 214, 38
	if err := f.store.SetPullRequestDetails(t.Context(), runID, "Fix crash", &additions, &deletions); err != nil {
		t.Fatalf("set PR details: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets",
		Ticket: github.Ticket("acme/gadgets", github.Issue{
			Number: 3, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "No PR", Body: "b",
		Station: "implement", CreatedAt: start.Add(-time.Minute),
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 sends its one PR with title and size, not a spec PR, and G-2 has no pullRequests key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	type pullRequest struct {
		Number    int    `json:"number"`
		URL       string `json:"url"`
		Title     string `json:"title"`
		Merged    *bool  `json:"merged"`
		Spec      *bool  `json:"spec"`
		Additions *int   `json:"additions"`
		Deletions *int   `json:"deletions"`
	}
	type shown struct {
		ID           string
		PullRequests []pullRequest
		HasKey       bool
	}
	var shownItems []shown
	for _, item := range got.Items {
		s := shown{ID: string(item["id"])}
		if raw, ok := item["pullRequests"]; ok {
			s.HasKey = true
			if err := json.Unmarshal(raw, &s.PullRequests); err != nil {
				t.Fatalf("decode pullRequests %s: %v", raw, err)
			}
		}
		shownItems = append(shownItems, s)
	}
	no := false
	want := []shown{
		{ID: `"G-2"`},
		{ID: `"G-1"`, HasKey: true, PullRequests: []pullRequest{{
			Number: 12, URL: "https://github.com/acme/widgets/pull/12", Title: "Fix crash",
			Merged: &no, Spec: &no, Additions: &additions, Deletions: &deletions,
		}}},
	}
	if diff := cmp.Diff(want, shownItems); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersMergedOnlyForAPRRecordedAsMerged(t *testing.T) {
	t.Parallel()

	// Given G-1 with PR #12 recorded as merged, and G-2 with PR #4 that is not recorded
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	if err := f.store.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
		Repo: "acme/widgets", Number: 12, MergeCommit: "abc", Title: "Widgets", MergedAt: start, ChangedLines: 3,
	}); err != nil {
		t.Fatalf("record size: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 3, Author: "octocat", CreatedAt: start.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Open", Body: "b",
		Station: "implement", CreatedAt: start.Add(-time.Minute),
	})
	otherRun, _, err := f.store.StartRun(t.Context(), "G", 2, start.Add(-time.Minute),
		entry(t, run.KindIssue, run.IssueData{Title: "Open"}, start.Add(-time.Minute)))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetPullRequest(t.Context(), otherRun, 4, "https://github.com/acme/widgets/pull/4"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1's pr answers merged true and G-2's pr has no merged
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []struct {
			ID string                     `json:"id"`
			PR map[string]json.RawMessage `json:"pr"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	merged := map[string]string{}
	for _, item := range got.Items {
		merged[item.ID] = string(item.PR["merged"])
	}
	want := map[string]string{"G-1": "true", "G-2": ""}
	if diff := cmp.Diff(want, merged); diff != "" {
		t.Errorf("merged by item (-want +got):\n%s", diff)
	}
}
