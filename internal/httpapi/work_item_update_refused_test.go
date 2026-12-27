package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// updateRefused is merge_pr's answer when GitHub refuses the update of PR #5's behind branch with a 403.
const updateRefused = "pull request #5 was not updated: GitHub refused the update: 403 Resource not accessible by " +
	"integration; nothing was merged. Do not work around this."

// mergePRStream is claude's stream of a merge_pr call answered as an error with answer.
func mergePRStream(t *testing.T, answer string) [][]byte {
	t.Helper()
	call, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{
		"id": "msg_01", "content": []any{map[string]any{
			"type": "tool_use", "id": "toolu_01", "name": "mcp__" + run.MCPServerName + "__merge_pr",
			"input": map[string]any{},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_01", "is_error": true, "content": answer},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return [][]byte{call, result}
}

func TestGetWorkItem_ShowsWhyGitHubRefusedTheBranchUpdate(t *testing.T) {
	// Given a session and G-1 whose run's merge_pr call was refused as GitHub refused the update of its branch
	f := newServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, admitted, entry(t, run.KindIssue, run.IssueData{
		Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:55:00Z",
	}, admitted))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	parser := agentcli.NewStreamParser(slog.New(slog.DiscardHandler))
	for _, line := range mergePRStream(t, updateRefused) {
		for _, o := range parser.Feed(line, admitted) {
			e, err := run.OutputEntry(o)
			if err != nil {
				t.Fatalf("convert %+v: %v", o, err)
			}
			if _, err := f.store.AddRunEntry(t.Context(), runID, e); err != nil {
				t.Fatalf("add entry: %v", err)
			}
		}
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the run's entries show the failed merge_pr call with GitHub's status and message
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	entries := decodeDetail(t, body).Run.Entries
	if len(entries) != 2 {
		t.Fatalf("entries = %v, want the issue and the tools entry", entries)
	}
	want := map[string]any{"kind": "tools", "tools": []any{
		map[string]any{"name": "merge_pr", "arg": "{}", "detail": updateRefused, "state": "failed"},
	}}
	if diff := cmp.Diff(want, entries[1]); diff != "" {
		t.Errorf("tools entry (-want +got):\n%s", diff)
	}
}
