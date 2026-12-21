package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// endGitHub is a fake GitHub for acme/widgets with PR #12 in prState, merged when prMerged is set, and issue #7 in
// issueState.
type endGitHub struct {
	prState    string
	prMerged   bool
	issueState string
}

func (g endGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/repos/acme/widgets/pulls/12":
		pr := map[string]any{"number": 12, "state": g.prState, "merged_at": nil}
		if g.prMerged {
			pr["merged_at"] = "2026-12-01T10:00:00Z"
		}
		_ = json.NewEncoder(w).Encode(pr)
	case "/repos/acme/widgets/issues/7":
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "title": "Label the button", "state": g.issueState})
	default:
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	}
}

// newEndServer serves G-1, whose run at implement failed with PR #12 recorded as its pull request when withPR is set,
// through a runner reading gh as GitHub.
func newEndServer(t *testing.T, gh endGitHub, withPR bool) oauthClient {
	t.Helper()
	c := newOAuthServer(t)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}
	c.f.runner.Pulls, c.f.runner.IssueReader = client, client
	t.Cleanup(c.f.runner.WaitMeasures)
	runID := startActivityRun(t, c.f, "G", start)
	if withPR {
		if err := c.f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.f.store.EndRun(t.Context(), runID, run.Failed, "claude exited 1", start); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return c
}

func TestEndWorkItemTool_RefusesNamingTheChecksWhenThePRAndTheIssueAreOpenAndRecordsNothing(t *testing.T) {
	// Given G-1 whose run failed, with its PR #12 open and its issue #7 open, and a connection given end_work_item
	c := newEndServer(t, endGitHub{prState: "open", issueState: "open"}, true)
	token := c.connectWith([]string{"end_work_item"})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"It was merged by hand"}`)

	// Then the call answers a tool error naming both checks, G-1 stays at implement with its failed run, and it has no
	// history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "PR #12 is open and issue #7 is open") {
		t.Errorf("end_work_item = %+v, want a tool error saying PR #12 is open and issue #7 is open", result)
	}
	if r := latestRun(t, c.f); r.Status != run.Failed || r.Station != "implement" {
		t.Errorf("latest run %+v, want still failed at implement", r)
	}
	if history := historyOf(t, c.f, "G", 1); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestEndWorkItemTool_EndsAWorkItemWhosePRIsMergedAndRecordsIt(t *testing.T) {
	// Given G-1 whose run failed, with its PR #12 merged and its issue #7 open, and a connection named "My laptop"
	// given end_work_item
	c := newEndServer(t, endGitHub{prState: "closed", prMerged: true, issueState: "open"}, true)
	token := c.connectWith([]string{"end_work_item"})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"It was merged by hand"}`)

	// Then G-1's latest run is done toward end, and its history holds one entry with the connection's name and reason
	var answer struct {
		Grounds string `json:"grounds"`
	}
	answerOf(t, "end_work_item", result, &answer)
	if answer.Grounds != "PR #12 is merged" {
		t.Errorf("grounds = %q, want PR #12 is merged", answer.Grounds)
	}
	if r := latestRun(t, c.f); r.Status != run.Done || r.Finish.Next != run.End {
		t.Errorf("latest run %+v, want done toward end", r)
	}
	if diff := cmp.Diff([]string{"via My laptop: ended work item — It was merged by hand"}, historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestEndWorkItemTool_EndsAWorkItemWithoutAPRWhoseIssueIsClosedAndRecordsIt(t *testing.T) {
	// Given G-1 whose run failed, with no PR and its issue #7 closed, and a connection named "My laptop" given
	// end_work_item
	c := newEndServer(t, endGitHub{issueState: "closed"}, false)
	token := c.connectWith([]string{"end_work_item"})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then G-1's latest run is done toward end, and its history holds one entry with the connection's name and reason
	if result.IsError {
		t.Fatalf("end_work_item = error %q", result.Content[0].Text)
	}
	if r := latestRun(t, c.f); r.Status != run.Done || r.Finish.Next != run.End {
		t.Errorf("latest run %+v, want done toward end", r)
	}
	if diff := cmp.Diff([]string{"via My laptop: ended work item — The issue was closed by hand"},
		historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestEndWorkItemTool_RefusesWhileARunIsRunningNamingItAndRecordsNothing(t *testing.T) {
	// Given G-1 with a running run at implement and its issue #7 closed, and a connection given end_work_item
	c := newOAuthServer(t)
	server := httptest.NewServer(endGitHub{issueState: "closed"})
	t.Cleanup(server.Close)
	c.f.runner.IssueReader = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}
	startActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"end_work_item"})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then the call answers a tool error naming the running run, which goes on, and G-1 has no history
	if !result.IsError || !strings.Contains(result.Content[0].Text, "implement 1 is running") {
		t.Errorf("end_work_item = %+v, want a tool error naming the running run", result)
	}
	if status := latestRunStatus(t, c.f); status != run.Running {
		t.Errorf("latest run is %s, want still running", status)
	}
	if history := historyOf(t, c.f, "G", 1); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}
