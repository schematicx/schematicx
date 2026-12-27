package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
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
	c.f.runner.Pulls, c.f.runner.Tickets = client, github.IssueTracker{Client: client}
	c.f.runner.Definition = definition.Fixed(factory.Definition{})
	t.Cleanup(c.f.runner.WaitMeasures)
	runID := startActivityRun(t, c.f, "G", start)
	if withPR {
		if err := c.f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.f.store.EndRun(t.Context(), runID, factory.RunFailed, "claude exited 1", start); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return c
}

func TestEndWorkItemTool_RefusesNamingTheChecksWhenThePRAndTheIssueAreOpenAndRecordsNothing(t *testing.T) {
	t.Parallel()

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
	if r := latestRun(t, c.f); r.Status != factory.RunFailed || r.Station != "implement" {
		t.Errorf("latest run %+v, want still failed at implement", r)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

func TestEndWorkItemTool_EndsAWorkItemWhosePRIsMergedAndRecordsIt(t *testing.T) {
	t.Parallel()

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
	if r := latestRun(t, c.f); r.Status != factory.RunDone || r.Finish.Next != run.End {
		t.Errorf("latest run %+v, want done toward end", r)
	}
	if diff := cmp.Diff([]string{"via My laptop: ended work item — It was merged by hand"}, historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestEndWorkItemTool_EndsAWorkItemWithoutAPRWhoseIssueIsClosedAndRecordsIt(t *testing.T) {
	t.Parallel()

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
	if r := latestRun(t, c.f); r.Status != factory.RunDone || r.Finish.Next != run.End {
		t.Errorf("latest run %+v, want done toward end", r)
	}
	if diff := cmp.Diff([]string{"via My laptop: ended work item — The issue was closed by hand"},
		historyTexts(t, c.f)); diff != "" {
		t.Errorf("history (-want +got):\n%s", diff)
	}
}

func TestEndWorkItemTool_RefusesWhileARunIsRunningNamingItAndRecordsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 with a running run at implement and its issue #7 closed, and a connection given end_work_item
	c := newOAuthServer(t)
	server := httptest.NewServer(endGitHub{issueState: "closed"})
	t.Cleanup(server.Close)
	c.f.runner.Tickets = github.IssueTracker{Client: &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}}
	startActivityRun(t, c.f, "G", start)
	token := c.connectWith([]string{"end_work_item"})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then the call answers a tool error naming the running run and saying to stop it first, the run goes on, and G-1
	// has no history
	text := result.Content[0].Text
	if !result.IsError || !strings.Contains(text, "implement 1 is running") ||
		!strings.Contains(text, "stop that run first") {
		t.Errorf("end_work_item = %+v, want a tool error naming the running run and saying to stop it", result)
	}
	if status := latestRunStatus(t, c.f); status != factory.RunRunning {
		t.Errorf("latest run is %s, want still running", status)
	}
	if history := historyOfG1(t, c.f); len(history) != 0 {
		t.Errorf("history = %+v, want none", history)
	}
}

// newWaitingEndServer serves G-1 with its issue #7 closed and a run at implement that park moves to waiting, and
// returns a client and a token of a connection given end_work_item.
func newWaitingEndServer(t *testing.T, park func(f fixture, runID int64)) (c oauthClient, token string) {
	t.Helper()
	c = newOAuthServer(t)
	server := httptest.NewServer(endGitHub{issueState: "closed"})
	t.Cleanup(server.Close)
	c.f.runner.Tickets = github.IssueTracker{Client: &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: factoryToken("t1")}}
	park(c.f, startActivityRun(t, c.f, "G", start))
	return c, c.connectWith([]string{"end_work_item"})
}

func TestEndWorkItemTool_AdvisesReplyingToARunWaitingForThePersonRatherThanStoppingIt(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run at implement waits for the person's reply
	c, token := newWaitingEndServer(t, func(f fixture, runID int64) {
		asked := entry(t, factory.KindQuestion, factory.QuestionData{Text: "Which label?", At: start.Format(time.RFC3339)}, start)
		if _, _, err := f.store.ParkRun(t.Context(), runID, asked, "Which label?"); err != nil {
			t.Fatalf("park run: %v", err)
		}
	})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then the refusal advises answering the run with reply and does not advise stopping it
	text := result.Content[0].Text
	if !result.IsError || !strings.Contains(text, "reply") || strings.Contains(text, "stop") {
		t.Errorf("end_work_item = %+v, want a tool error advising reply and not stopping the run", result)
	}
}

func TestEndWorkItemTool_AdvisesWaitingForTheSpawnsOfARunWaitingOnThem(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run at implement waits for the agents it spawned
	c, token := newWaitingEndServer(t, func(f fixture, runID int64) {
		if _, err := f.store.ParkRunOnSpawns(t.Context(), runID); err != nil {
			t.Fatalf("park run on spawns: %v", err)
		}
	})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then the refusal advises waiting for its spawned agents and neither stopping it nor replying to it
	text := result.Content[0].Text
	if !result.IsError || !strings.Contains(text, "spawned") || strings.Contains(text, "stop that run") ||
		strings.Contains(text, "reply") {
		t.Errorf("end_work_item = %+v, want a tool error advising to wait for the spawned agents", result)
	}
}

func TestEndWorkItemTool_AdvisesWaitingForARepliedRunToGoOnRatherThanReplyingAgain(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run at implement has the person's reply and waits for the runner to resume it
	c, token := newWaitingEndServer(t, func(f fixture, runID int64) {
		asked := entry(t, factory.KindQuestion, factory.QuestionData{Text: "Which label?", At: start.Format(time.RFC3339)}, start)
		if _, _, err := f.store.ParkRun(t.Context(), runID, asked, "Which label?"); err != nil {
			t.Fatalf("park run: %v", err)
		}
		replied := entry(t, factory.KindReply, factory.MessageData{Text: "Save"}, start)
		if _, _, err := f.store.ReplyToRun(t.Context(), "G", 1, "implement", 1, replied, "Save", nil); err != nil {
			t.Fatalf("reply to run: %v", err)
		}
	})

	// When it ends G-1
	result := c.callWith(token, "end_work_item", `{"ref":"G-1","reason":"The issue was closed by hand"}`)

	// Then the refusal advises waiting for the run to go on and neither replying to it nor stopping it
	text := result.Content[0].Text
	if !result.IsError || !strings.Contains(text, "goes on") || strings.Contains(text, "with reply") ||
		strings.Contains(text, "stop that run") {
		t.Errorf("end_work_item = %+v, want a tool error advising to wait for the replied run to go on", result)
	}
}
