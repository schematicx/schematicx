package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/usage"
)

func TestGetWorkItem_SendsTheSamePullRequestsAsTheList(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		merged bool
	}{
		{name: "open PR"},
		{name: "merged PR", merged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 with PR #12 read from GitHub as Fix crash, +214 -38, recorded as merged or not
			f := newServer(t)
			runID := insertRunningRun(t, f)
			if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
				t.Fatalf("set PR: %v", err)
			}
			additions, deletions := 214, 38
			if err := f.store.SetPullRequestDetails(t.Context(), runID, "Fix crash", &additions, &deletions); err != nil {
				t.Fatalf("set PR details: %v", err)
			}
			if tt.merged {
				if err := f.store.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
					Repo: "acme/widgets", Number: 12, MergeCommit: "abc", Title: "Fix crash", MergedAt: start,
					ChangedLines: 252,
				}); err != nil {
					t.Fatalf("record size: %v", err)
				}
			}

			// When getting G-1 and the work items list
			code, body := getAuthed(t, f, "/api/work-items/G-1")
			listCode, listBody := getWorkItems(t, f)

			// Then the detail's pullRequests equals the list's for G-1, with title, merged and size
			if code != http.StatusOK || listCode != http.StatusOK {
				t.Fatalf("GET detail = %d %q, list = %d %q, want 200s", code, body, listCode, listBody)
			}
			detail := decodeDetail(t, body)
			list := decodeWorkItems(t, listBody)
			if len(list.Items) != 1 || list.Items[0].ID != "G-1" {
				t.Fatalf("list items = %+v, want only G-1", list.Items)
			}
			want := []pullRequestWire{{
				Number: 12, URL: "https://github.com/acme/widgets/pull/12", Title: "Fix crash", Merged: tt.merged,
				Additions: &additions, Deletions: &deletions,
			}}
			if diff := cmp.Diff(want, list.Items[0].PullRequests); diff != "" {
				t.Fatalf("list pullRequests (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(list.Items[0].PullRequests, detail.PullRequests); diff != "" {
				t.Errorf("detail pullRequests (-list +detail):\n%s", diff)
			}
		})
	}
}

func TestGetWorkItem_OmitsPullRequestsWhenNoPRIsStored(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 without a PR
	f := newServer(t)
	insertRunningRun(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the answer has no pullRequests key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if prs, ok := fields["pullRequests"]; ok {
		t.Errorf("pullRequests = %s, want no pullRequests key", prs)
	}
}
