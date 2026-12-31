package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/usage"
)

// WorkItem is exported so cmp can compare the embedded fields.
type WorkItem = workItemWire

// workItemDetailResponse mirrors WorkItemDetailResponse in web/src/types.ts.
type workItemDetailResponse struct {
	WorkItem
	Seq    int64       `json:"seq"`
	Run    runWire     `json:"run"`
	Agents []agentWire `json:"agents"`
	// WaitingOnSpawns has no omitempty, so a missing field fails the decode instead of reading as 0.
	WaitingOnSpawns *int `json:"waitingOnSpawns"`
	AskingAgent     int  `json:"askingAgent,omitempty"`
}

// prWire mirrors the pr field of WorkItemWire in web/src/types.ts.
type prWire struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Merged bool   `json:"merged,omitempty"`
}

// runWire mirrors RunWire in web/src/types.ts, with entries left as JSON objects.
type runWire struct {
	StartedAt      string           `json:"startedAt"`
	EndedAt        string           `json:"endedAt,omitempty"`
	ElapsedSeconds int64            `json:"elapsedSeconds"`
	FailureReason  string           `json:"failureReason,omitempty"`
	Provider       string           `json:"provider"`
	Model          string           `json:"model,omitempty"`
	Entries        []map[string]any `json:"entries"`
}

func getAuthed(t *testing.T, f fixture, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", path, err)
	}
	return resp.StatusCode, string(body)
}

func decodeDetail(t *testing.T, body string) workItemDetailResponse {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var got workItemDetailResponse
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return got
}

func entry(t *testing.T, kind string, data any, at time.Time) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(kind, data, at)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// insertDoneRun stores G-1, admitted 10 minutes before now, with a run started 8 minutes before now that holds an
// issue, a message and a done entry and ended done 3 minutes before now.
func insertDoneRun(t *testing.T, f fixture) {
	t.Helper()
	admitted := start.Add(-10 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	started, ended := start.Add(-8*time.Minute), start.Add(-3*time.Minute)
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, started, entry(t, factory.KindIssue, factory.IssueData{
		Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:52:00Z",
	}, started))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := f.store.AddRunEntry(t.Context(), runID,
		entry(t, factory.KindMessage, factory.MessageData{Text: "Adding the label."}, started)); err != nil {
		t.Fatalf("add message: %v", err)
	}
	if _, err := f.store.AddRunEntry(t.Context(), runID,
		entry(t, factory.KindDone, factory.EndData{At: "2026-12-16T08:57:00Z", Text: "Labelled."}, ended)); err != nil {
		t.Fatalf("add done: %v", err)
	}
	if _, err := f.store.EndRun(t.Context(), runID, factory.RunDone, "", ended); err != nil {
		t.Fatalf("end run: %v", err)
	}
}

func TestGetWorkItem_AnswersTheRunWithItsEntriesAndTheChangeCount(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run holds three entries and ended done
	f := newServer(t)
	insertDoneRun(t, f)

	// When getting g-1, the letter in lower case
	code, body := getAuthed(t, f, "/api/work-items/g-1")

	// Then it answers 200 with the done run, its entries as RunEntryWire and seq 4 for three entries and one status
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/g-1 = %d %q, want 200", code, body)
	}
	want := workItemDetailResponse{
		WorkItem: WorkItem{
			ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:50:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
			Status: "done", StartedAt: "2026-12-16T08:52:00Z", AgentNumber: 1,
		},
		Seq: 4,
		Run: runWire{
			StartedAt: "2026-12-16T08:52:00Z", EndedAt: "2026-12-16T08:57:00Z", ElapsedSeconds: 300,
			Provider: "claude",
			Entries: []map[string]any{
				{
					"kind": "issue", "title": "Label the button", "body": "No label.", "label": "ready",
					"at": "2026-12-16T08:52:00Z",
				},
				{"kind": "message", "text": "Adding the label."},
				{"kind": "done", "at": "2026-12-16T08:57:00Z", "text": "Labelled."},
			},
		},
		Agents: []agentWire{{
			Station: "implement", Number: 1, Status: "done", StartedAt: "2026-12-16T08:52:00Z",
			EndedAt: "2026-12-16T08:57:00Z", Provider: "claude",
		}},
		WaitingOnSpawns: new(0),
	}
	if diff := cmp.Diff(want, decodeDetail(t, body)); diff != "" {
		t.Errorf("work item (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_AnswersAToolsEntryAsRunEntryWire(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose running run holds a tools entry with an ok and a failed tool call
	f := newServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, admitted, entry(t, factory.KindIssue, factory.IssueData{
		Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:55:00Z",
	}, admitted))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	tools := factory.ToolsData{Tools: []factory.ToolCall{
		{Name: "Read", Arg: "web/src/Button.tsx", Detail: "export function Button() {", State: factory.ToolOK},
		{Name: "Bash", Arg: "npm test", Detail: "npm ERR! missing script: test", State: factory.ToolFailed},
	}}
	seq, err := f.store.AddRunEntry(t.Context(), runID, entry(t, factory.KindTools, tools, admitted))
	if err != nil {
		t.Fatalf("add tools: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the second entry is the tools entry with its seq and each call's name, arg, detail and state
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	entries := decodeDetail(t, body).Run.Entries
	if len(entries) != 2 {
		t.Fatalf("entries = %v, want the issue and the tools entry", entries)
	}
	want := map[string]any{"kind": "tools", "seq": float64(seq), "tools": []any{
		map[string]any{
			"name": "Read", "arg": "web/src/Button.tsx", "detail": "export function Button() {", "state": "ok",
		},
		map[string]any{"name": "Bash", "arg": "npm test", "detail": "npm ERR! missing script: test", "state": "failed"},
	}}
	if diff := cmp.Diff(want, entries[1]); diff != "" {
		t.Errorf("tools entry (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ShowsAWorkItemWithoutARunAsRunningSinceItsAdmission(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 admitted 5 minutes before now, with no run yet
	f := newServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it answers 200, running since its admission, with a run without entries
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	elapsed := 300
	want := workItemDetailResponse{
		WorkItem: WorkItem{
			ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
			Status: "running", StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: &elapsed,
		},
		Run: runWire{
			StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: 300, Provider: "claude", Entries: []map[string]any{},
		},
		Agents: []agentWire{{
			Station: "implement", Number: 1, Status: "running", StartedAt: "2026-12-16T08:55:00Z", Provider: "claude",
		}},
		WaitingOnSpawns: new(0),
	}
	if diff := cmp.Diff(want, decodeDetail(t, body)); diff != "" {
		t.Errorf("work item (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_AnswersAnUnknownReferenceWith404(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 stored
	f := newServer(t)
	insertDoneRun(t, f)

	// When getting G-999
	code, body := getAuthed(t, f, "/api/work-items/G-999")

	// Then it answers 404
	if code != http.StatusNotFound {
		t.Errorf("GET /api/work-items/G-999 = %d %q, want 404", code, body)
	}
}

func TestListWorkItems_ShowsAWorkItemWhoseRunIsDoneAsDoneWithoutElapsedSeconds(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run started 8 minutes before now and ended done
	f := newServer(t)
	insertDoneRun(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 is done, started when its run started, without elapsedSeconds
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	want := []workItemWire{{
		ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:50:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
		Status:    "done",
		StartedAt: "2026-12-16T08:52:00Z", AgentNumber: 1,
	}}
	if diff := cmp.Diff(want, decodeWorkItems(t, body).Items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

// insertFailedRun stores G-1, admitted 10 minutes before now, with a run started 8 minutes before now that ended
// failed 3 minutes before now, saying boom: bad credentials.
func insertFailedRun(t *testing.T, f fixture) {
	t.Helper()
	admitted := start.Add(-10 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	started, ended := start.Add(-8*time.Minute), start.Add(-3*time.Minute)
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, started, entry(t, factory.KindIssue, factory.IssueData{
		Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:52:00Z",
	}, started))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	reason := "boom: bad credentials"
	if _, err := f.store.AddRunEntry(t.Context(), runID,
		entry(t, factory.KindFailed, factory.EndData{At: "2026-12-16T08:57:00Z", Text: reason}, ended)); err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if _, err := f.store.EndRun(t.Context(), runID, factory.RunFailed, reason, ended); err != nil {
		t.Fatalf("end run: %v", err)
	}
}

func TestGetWorkItem_AnswersAFailedRunWithItsEndAndFailureReason(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run ended failed with boom: bad credentials
	f := newServer(t)
	insertFailedRun(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it answers the work item as failed, and the run with its end, its reason and the failed entry
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if got.Status != "failed" {
		t.Errorf("status = %q, want failed", got.Status)
	}
	if got.Run.EndedAt != "2026-12-16T08:57:00Z" || got.Run.FailureReason != "boom: bad credentials" {
		t.Errorf("run ended %q with reason %q, want 2026-12-16T08:57:00Z and boom: bad credentials",
			got.Run.EndedAt, got.Run.FailureReason)
	}
	last := got.Run.Entries[len(got.Run.Entries)-1]
	want := map[string]any{"kind": "failed", "at": "2026-12-16T08:57:00Z", "text": "boom: bad credentials"}
	if diff := cmp.Diff(want, last); diff != "" {
		t.Errorf("last entry (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_ShowsAWorkItemWhoseRunFailedAsFailed(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run ended failed
	f := newServer(t)
	insertFailedRun(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 is failed, without elapsedSeconds
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	want := []workItemWire{{
		ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:50:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
		Status:    "failed",
		StartedAt: "2026-12-16T08:52:00Z", FailReason: "boom: bad credentials", AgentNumber: 1,
	}}
	if diff := cmp.Diff(want, decodeWorkItems(t, body).Items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

// insertRunningRun stores G-1 with a running run that holds its issue entry and answers the run's id.
func insertRunningRun(t *testing.T, f fixture) int64 {
	t.Helper()
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	runID, _, err := f.store.StartRun(t.Context(), "G", 1, admitted, entry(t, factory.KindIssue, factory.IssueData{
		Title: "Label the button", Body: "No label.", Label: "ready", At: "2026-12-16T08:55:00Z",
	}, admitted))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	return runID
}

func TestGetWorkItem_AnswersTheStoredPRWithItsNumberAndURL(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose work item has PR #12 stored
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it answers pr with number 12 and the PR's URL
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	want := &prWire{Number: 12, URL: "https://github.com/acme/widgets/pull/12"}
	if diff := cmp.Diff(want, decodeDetail(t, body).PR); diff != "" {
		t.Errorf("pr (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_AnswersMergedForAPRRecordedAsMerged(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose PR #12 is recorded as merged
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

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then its pr answers merged true
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	want := &prWire{Number: 12, URL: "https://github.com/acme/widgets/pull/12", Merged: true}
	if diff := cmp.Diff(want, decodeDetail(t, body).PR); diff != "" {
		t.Errorf("pr (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_OmitsPRWhenNoneIsStored(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 without a PR
	f := newServer(t)
	insertRunningRun(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the answer has no pr field
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if pr, ok := fields["pr"]; ok {
		t.Errorf("pr = %s, want no pr field", pr)
	}
}

// parkRun parks the running run runID with the question "Which label?" asked at start, as ask_person does, and answers
// the stored question entry and the seq of the waiting status.
func parkRun(t *testing.T, f fixture, runID int64) (question factory.Entry, waitSeq int64) {
	t.Helper()
	question = entry(t, factory.KindQuestion, factory.QuestionData{Text: "Which label?", At: "2026-12-16T09:00:00Z"}, start)
	entrySeq, waitSeq, err := f.store.ParkRun(t.Context(), runID, question, "Which label?")
	if err != nil {
		t.Fatalf("park run: %v", err)
	}
	question.Seq = entrySeq
	return question, waitSeq
}

func TestListWorkItems_ShowsAWorkItemWhoseRunWaitsAsNeedsInputWithoutElapsedSeconds(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run started 5 minutes before now and waits for the person
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 needs input, started when its run started, without elapsedSeconds
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	want := []workItemWire{{
		ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
		Status: "needs-input", StartedAt: "2026-12-16T08:55:00Z", AgentNumber: 1,
	}}
	if diff := cmp.Diff(want, decodeWorkItems(t, body).Items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

// holdRun ends the running run runID done to review and holds G-1, with PR #12, for pr_merged, as the engine does at a
// station that waits for it.
func holdRun(t *testing.T, f fixture, runID int64) {
	t.Helper()
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	done := entry(t, factory.KindDone, factory.EndData{At: "2026-12-16T09:00:00Z", Text: "Done.", Next: "review"}, start)
	if _, _, err := f.store.FinishRunAndHold(t.Context(), runID, done, factory.Finish{Short: "done", Next: "review"},
		factory.WaitPRMerged, start); err != nil {
		t.Fatalf("hold: %v", err)
	}
}

func TestListWorkItems_ShowsAWorkItemHeldForItsPRAsNeedsInputWaitingOnGitHub(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run finished at implement and is held there until PR #12 merges
	f := newServer(t)
	holdRun(t, f, insertRunningRun(t, f))

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 needs input, waiting on GitHub for pr_merged of PR #12
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	want := []workItemWire{{
		ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
		Status: "needs-input", StartedAt: "2026-12-16T08:55:00Z",
		WaitingOn: "github", WaitingFor: "pr_merged", WaitingPR: 12, AgentNumber: 1,
		PR:           &prWire{Number: 12, URL: "https://github.com/acme/widgets/pull/12"},
		PullRequests: []pullRequestWire{{Number: 12, URL: "https://github.com/acme/widgets/pull/12"}},
	}}
	if diff := cmp.Diff(want, decodeWorkItems(t, body).Items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_ShowsAWorkItemHeldForASignInAsWaitingOnTheSignInOfItsServer(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run at implement is held until a sign-in to the MCP server sentry
	f := newServer(t)
	runID := insertRunningRun(t, f)
	event := entry(t, factory.KindEvent, factory.EventData{Event: factory.EventSignInNeeded, Server: "sentry"}, start)
	if _, _, _, err := f.store.HoldRunForSignIn(t.Context(), runID, event, "sentry", "", start); err != nil {
		t.Fatalf("hold: %v", err)
	}

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 needs input, waiting on the sign-in to sentry
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1", items)
	}
	got := items[0]
	want := [4]string{"needs-input", "sign_in", "mcp_sign_in", "sentry"}
	if diff := cmp.Diff(want, [4]string{got.Status, got.WaitingOn, got.WaitingFor, got.WaitingServer}); diff != "" {
		t.Errorf("status, waitingOn, waitingFor, waitingServer (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_GivesNoWaitingPRForASignInHoldOfAWorkItemWithAPR(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 with PR #12 whose run at implement is held until a sign-in to the MCP server sentry
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	event := entry(t, factory.KindEvent, factory.EventData{Event: factory.EventSignInNeeded, Server: "sentry"}, start)
	if _, _, _, err := f.store.HoldRunForSignIn(t.Context(), runID, event, "sentry", "", start); err != nil {
		t.Fatalf("hold: %v", err)
	}

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 waits on the sign-in with no waitingPr
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 || items[0].WaitingOn != "sign_in" || items[0].WaitingPR != 0 {
		t.Errorf("items = %+v, want G-1 waiting on sign_in with no waitingPr", items)
	}
}

func TestGetWorkItem_ShowsAWorkItemHeldForItsPRAsNeedsInputWaitingOnGitHub(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run finished at implement and is held there until PR #12 merges
	f := newServer(t)
	holdRun(t, f, insertRunningRun(t, f))

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then G-1 needs input, waiting on GitHub for pr_merged of PR #12
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	wait := []any{got.Status, got.WaitingOn, got.WaitingFor, got.WaitingPR}
	if diff := cmp.Diff([]any{"needs-input", "github", "pr_merged", 12}, wait); diff != "" {
		t.Errorf("status and wait (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ShowsAWorkItemAtAWaitStationAsNeedsInputWithNoAgentThere(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 with PR #12 whose run at implement finished into merge, a wait station for pr_merged
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	done := entry(t, factory.KindDone, factory.EndData{At: "2026-12-16T09:00:00Z", Text: "Done.", Next: "merge"}, start)
	if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, factory.Finish{Short: "done", Next: "merge"},
		factory.Arrival{Station: "merge", Wait: factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: "deploy"}}, start); err != nil {
		t.Fatalf("move: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then G-1 is at merge and needs input, waiting on GitHub for pr_merged of PR #12, with only implement's agent
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	wait := []any{got.Station, got.Status, got.WaitingOn, got.WaitingFor, got.WaitingPR}
	if diff := cmp.Diff([]any{"merge", "needs-input", "github", "pr_merged", 12}, wait); diff != "" {
		t.Errorf("station, status and wait (-want +got):\n%s", diff)
	}
	stations := make([]string, 0, len(got.Agents))
	for _, a := range got.Agents {
		stations = append(stations, a.Station)
	}
	if diff := cmp.Diff([]string{"implement"}, stations); diff != "" {
		t.Errorf("agents' stations (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_LeavesOutTheWaitFieldsOfAWorkItemThatIsNotHeld(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 with a running run
	f := newServer(t)
	insertRunningRun(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the answer has no waitingOn, waitingFor or waitingPr field
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	for _, name := range []string{"waitingOn", "waitingFor", "waitingPr"} {
		if v, ok := fields[name]; ok {
			t.Errorf("%s = %s, want no such field", name, v)
		}
	}
}

func TestGetWorkItem_ShowsAWaitingRunsAgentAsWaitingWithItsQuestionEntry(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run asked "Which label?" and waits for the person
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the work item needs input, its agent waits without an end, and the run's last entry is the question
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if got.Status != "needs-input" {
		t.Errorf("status = %q, want needs-input", got.Status)
	}
	wantAgents := []agentWire{{
		Station: "implement", Number: 1, Status: "waiting", StartedAt: "2026-12-16T08:55:00Z", Provider: "claude",
	}}
	if diff := cmp.Diff(wantAgents, got.Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
	wantEntries := []map[string]any{
		{
			"kind": "issue", "title": "Label the button", "body": "No label.", "label": "ready",
			"at": "2026-12-16T08:55:00Z",
		},
		{"kind": "question", "text": "Which label?", "at": "2026-12-16T09:00:00Z"},
	}
	if diff := cmp.Diff(wantEntries, got.Run.Entries); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_CountsTheSpawnsBuildWaitsOnAndDoesNotNeedInput(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 spawned two reviews and waits on them
	f := newServer(t)
	build, _, _ := insertBuildWithTwoReviews(t, f)
	if _, err := f.store.ParkRunOnSpawns(t.Context(), build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}

	// When getting G-1 and listing the work items
	code, body := getAuthed(t, f, "/api/work-items/G-1")
	listCode, listBody := getAuthed(t, f, "/api/work-items")

	// Then G-1 waits on 2 spawns and is running, not needs-input, in both answers, and build 1 is waiting
	if code != http.StatusOK || listCode != http.StatusOK {
		t.Fatalf("GET G-1 = %d %q, GET list = %d %q, want 200", code, body, listCode, listBody)
	}
	got := decodeDetail(t, body)
	items := decodeWorkItems(t, listBody).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1 alone", items)
	}
	shown := []any{*got.WaitingOnSpawns, got.Status, items[0].Status, got.Agents[0].Status}
	if diff := cmp.Diff([]any{2, "running", "running", "waiting"}, shown); diff != "" {
		t.Errorf("waitingOnSpawns, status, listed status, build's status (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_CountsNoSpawnsOnceBuildCollectedThem(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 waited on two reviews, both done, and collected them
	f := newServer(t)
	build, review1, review2 := insertBuildWithTwoReviews(t, f)
	if _, err := f.store.ParkRunOnSpawns(t.Context(), build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	startSpawn(t, f, review2, start.Add(-6*time.Minute), "Reviewing the UI.")
	for _, id := range []int64{review1, review2} {
		done := entry(t, factory.KindDone, factory.EndData{At: "2026-12-16T08:59:00Z", Text: "Fine."}, start.Add(-time.Minute))
		finish := factory.Finish{Summary: "Fine.", Short: "fine"}
		if _, _, err := f.store.EndRunWithEntry(t.Context(), id, done, factory.RunDone, "", finish, start.Add(-time.Minute)); err != nil {
			t.Fatalf("end spawn %d: %v", id, err)
		}
	}
	if _, err := f.store.CollectSpawns(t.Context(), build); err != nil {
		t.Fatalf("collect spawns: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then G-1 waits on no spawns and is running
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if diff := cmp.Diff([]any{0, "running"}, []any{*got.WaitingOnSpawns, got.Status}); diff != "" {
		t.Errorf("waitingOnSpawns and status (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_AnswersTheProviderAndModelOfACodexRunAndItsAgent(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose running run is a codex run given the model gpt-5
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetRunProvider(t.Context(), runID, "codex", "gpt-5"); err != nil {
		t.Fatalf("set run provider: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the run carries codex and gpt-5, and its agent carries codex
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if got.Run.Provider != "codex" || got.Run.Model != "gpt-5" {
		t.Errorf("run provider, model = %q, %q, want codex, gpt-5", got.Run.Provider, got.Run.Model)
	}
	if len(got.Agents) != 1 || got.Agents[0].Provider != "codex" {
		t.Errorf("agents = %+v, want one agent on codex", got.Agents)
	}
}

func TestGetWorkItem_AnswersClaudeWithoutAModelForARunStoredWithoutAProvider(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose running run was stored without a provider, as runs before providers were
	f := newServer(t)
	insertRunningRun(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the run and its agent carry claude, and the run no model
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if got.Run.Provider != "claude" || got.Run.Model != "" {
		t.Errorf("run provider, model = %q, %q, want claude and none", got.Run.Provider, got.Run.Model)
	}
	if len(got.Agents) != 1 || got.Agents[0].Provider != "claude" {
		t.Errorf("agents = %+v, want one agent on claude", got.Agents)
	}
}

func insertScheduledAndIssueItems(t *testing.T, f fixture) {
	t.Helper()
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "implement", CreatedAt: admitted,
	})
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Station: "sweep", ScheduledBy: "sweep",
		Title: "Sweep · Wed 09:00", CreatedAt: admitted,
	})
}

func rawItemKeys(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return got
}

func TestListWorkItems_ShowsTheStationThatScheduledAnItemAndNoneForAnIssueItem(t *testing.T) {
	t.Parallel()

	// Given a session, G-1 made from issue 7 and G-2 scheduled by station sweep
	f := newServer(t)
	insertScheduledAndIssueItems(t, f)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-2 has issue 0 and scheduledBy sweep, and G-1 has no scheduledBy key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	got := map[string]map[string]string{}
	for _, item := range raw.Items {
		got[string(item["id"])] = map[string]string{
			"issue": string(item["issue"]), "scheduledBy": string(item["scheduledBy"]),
		}
	}
	want := map[string]map[string]string{
		`"G-1"`: {"issue": "7", "scheduledBy": ""},
		`"G-2"`: {"issue": "0", "scheduledBy": `"sweep"`},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("issue and scheduledBy per item (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ShowsTheStationThatScheduledTheItem(t *testing.T) {
	t.Parallel()

	// Given a session and G-2 scheduled by station sweep
	f := newServer(t)
	insertScheduledAndIssueItems(t, f)

	// When getting G-2
	code, body := getAuthed(t, f, "/api/work-items/G-2")

	// Then it answers issue 0 and scheduledBy sweep
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-2 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	if got.Issue != 0 || got.ScheduledBy != "sweep" {
		t.Errorf("issue, scheduledBy = %d, %q, want 0, %q", got.Issue, got.ScheduledBy, "sweep")
	}
}

func TestGetWorkItem_LeavesOutScheduledByForAnIssueItem(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 made from issue 7
	f := newServer(t)
	insertScheduledAndIssueItems(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then its JSON has no scheduledBy key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	if v, ok := rawItemKeys(t, body)["scheduledBy"]; ok {
		t.Errorf("scheduledBy = %s, want no key", v)
	}
}

// insertBuildWaitingOnAnAskingReview inserts G-1 whose build 1 waits on two reviews, the first of which asks the person
// "Which label?".
func insertBuildWaitingOnAnAskingReview(t *testing.T, f fixture) {
	t.Helper()
	build, review1, _ := insertBuildWithTwoReviews(t, f)
	if _, err := f.store.ParkRunOnSpawns(t.Context(), build); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	parkRun(t, f, review1)
}

func TestListWorkItems_NamesTheStationOfASpawnedAgentWaitingForThePerson(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build waits on its reviews, the first of which asks the person
	f := newServer(t)
	insertBuildWaitingOnAnAskingReview(t, f)

	// When listing the work items
	code, body := getAuthed(t, f, "/api/work-items")

	// Then G-1 is running and names review as the station asking
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1 alone", items)
	}
	if diff := cmp.Diff([]string{"running", "review"}, []string{items[0].Status, items[0].AskingStation}); diff != "" {
		t.Errorf("status and askingStation (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_NamesTheSpawnedAgentWaitingForThePerson(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build waits on its reviews, the first of which asks the person
	f := newServer(t)
	insertBuildWaitingOnAnAskingReview(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it names review 1 as the agent asking
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	d := decodeDetail(t, body)
	if diff := cmp.Diff([]any{"review", 1}, []any{d.AskingStation, d.AskingAgent}); diff != "" {
		t.Errorf("askingStation and askingAgent (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_NamesNoAskingStationOnceThePersonRepliedToTheSpawnedAgent(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose asking review has a reply the engine has not resumed it on yet
	f := newServer(t)
	insertBuildWaitingOnAnAskingReview(t, f)
	reply := entry(t, factory.KindReply, factory.ReplyData{Text: "Save.", At: "2026-12-16T09:01:00Z"}, start)
	if _, _, err := f.store.ReplyToRun(t.Context(), "G", 1, "review", 1, reply, "Save.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When listing the work items
	code, body := getAuthed(t, f, "/api/work-items")

	// Then G-1 is running and names no station asking
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1 alone", items)
	}
	if diff := cmp.Diff([]string{"running", ""}, []string{items[0].Status, items[0].AskingStation}); diff != "" {
		t.Errorf("status and askingStation (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_MarksAWaitingRunWhoseReplyIsPendingAsReplied(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose run asked the person and has a reply the engine has not resumed it on yet
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))
	reply := entry(t, factory.KindReply, factory.ReplyData{Text: "Save.", At: "2026-12-16T09:01:00Z"}, start)
	if _, _, err := f.store.ReplyToRun(t.Context(), "G", 1, "implement", 1, reply, "Save.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 still needs input, as its run still waits, and is marked replied
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	want := []workItemWire{{
		ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Label the button", Repo: "acme/widgets", Factory: "gizmo", Station: "implement",
		Status: "needs-input", StartedAt: "2026-12-16T08:55:00Z", Replied: true, AgentNumber: 1,
	}}
	if diff := cmp.Diff(want, decodeWorkItems(t, body).Items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_AnswersWhoOpenedTheIssueAndWhen(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 made from issue 7, opened by octocat an hour before its admission
	f := newServer(t)
	insertScheduledAndIssueItems(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it answers openedBy octocat and openedAt the issue's creation time
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	raw := rawItemKeys(t, body)
	want := []string{`"octocat"`, `"2026-12-16T07:55:00Z"`}
	if diff := cmp.Diff(want, []string{string(raw["openedBy"]), string(raw["openedAt"])}); diff != "" {
		t.Errorf("openedBy, openedAt (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_LeavesOutWhoOpenedForAScheduledItem(t *testing.T) {
	t.Parallel()

	// Given a session and G-2 scheduled by station sweep, which has no issue
	f := newServer(t)
	insertScheduledAndIssueItems(t, f)

	// When getting G-2
	code, body := getAuthed(t, f, "/api/work-items/G-2")

	// Then it has no openedBy or openedAt key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-2 = %d %q, want 200", code, body)
	}
	raw := rawItemKeys(t, body)
	for _, key := range []string{"openedBy", "openedAt"} {
		if _, ok := raw[key]; ok {
			t.Errorf("G-2 has %s %s, want none", key, raw[key])
		}
	}
}

func TestGetWorkItem_AnswersTheTicketOfAnItemFromJira(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 made from Jira's ABC-7
	f := newServer(t)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: &factory.Ticket{
			Tracker: "jira", Key: "ABC-7", URL: "https://example.atlassian.net/browse/ABC-7", State: factory.InProgress,
		},
		Title: "Label the button", Station: "implement", CreatedAt: start,
	})

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it answers the ticket's tracker, key and URL
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	var got map[string]string
	if err := json.Unmarshal(rawItemKeys(t, body)["ticket"], &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"tracker": "jira", "key": "ABC-7", "url": "https://example.atlassian.net/browse/ABC-7",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ticket (-want +got):\n%s", diff)
	}
}
