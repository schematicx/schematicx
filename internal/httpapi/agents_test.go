package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// agentWire mirrors AgentWire in web/src/types.ts.
type agentWire struct {
	Station   string `json:"station"`
	Number    int    `json:"number"`
	Status    string `json:"status"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Short     string `json:"short,omitempty"`
}

func decodeRun(t *testing.T, body string) runWire {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var got runWire
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return got
}

// insertBuildReviewBuild stores G-1 that went build → review → build: build 1 started 20 minutes before now and was
// done 15 before, review 1 ran from 14 to 10 minutes before now with outcome changes, and build 2 runs since 9 minutes
// before now.
func insertBuildReviewBuild(t *testing.T, f fixture) {
	t.Helper()
	admitted := start.Add(-21 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Label the button", Body: "No label.",
		Author: "octocat", IssueCreatedAt: admitted.Add(-time.Hour), Station: "build", CreatedAt: admitted,
	})
	startAt := func(at time.Time, text string) int64 {
		runID, _, err := f.store.StartRun(t.Context(), "G", 1, at,
			entry(t, run.KindMessage, run.MessageData{Text: text}, at))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		return runID
	}
	finishAt := func(runID int64, at time.Time, finish run.Finish) {
		done := entry(t, run.KindDone, run.EndData{At: at.UTC().Format(time.RFC3339), Text: finish.Short}, at)
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, run.WaitStation{}, at); err != nil {
			t.Fatalf("finish run %d: %v", runID, err)
		}
	}
	finishAt(startAt(start.Add(-20*time.Minute), "Building."), start.Add(-15*time.Minute),
		run.Finish{Summary: "Built.\nNext: **Review**", Short: "built it", Outcome: "built", Next: "review"})
	finishAt(startAt(start.Add(-14*time.Minute), "Reviewing."), start.Add(-10*time.Minute),
		run.Finish{Summary: "Needs tests.\nNext: **Build**", Short: "needs tests", Outcome: "changes", Next: "build"})
	startAt(start.Add(-9*time.Minute), "Building again.")
}

func TestGetWorkItem_ListsEachAgentInOrderAndAnswersTheCurrentAgentsRun(t *testing.T) {
	// Given a session and G-1 that went build → review → build
	f := newServer(t)
	insertBuildReviewBuild(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the agents are build 1 and review 1 done with their outcome and short, then build 2 running, whose run it is
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	got := decodeDetail(t, body)
	want := []agentWire{
		{
			Station: "build", Number: 1, Status: "done", StartedAt: "2026-12-16T08:40:00Z",
			EndedAt: "2026-12-16T08:45:00Z", Outcome: "built", Short: "built it",
		},
		{
			Station: "review", Number: 1, Status: "done", StartedAt: "2026-12-16T08:46:00Z",
			EndedAt: "2026-12-16T08:50:00Z", Outcome: "changes", Short: "needs tests",
		},
		{Station: "build", Number: 2, Status: "running", StartedAt: "2026-12-16T08:51:00Z"},
	}
	if diff := cmp.Diff(want, got.Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
	if got.Run.StartedAt != "2026-12-16T08:51:00Z" || len(got.Run.Entries) != 1 ||
		got.Run.Entries[0]["text"] != "Building again." {
		t.Errorf("run = %+v, want build 2's run", got.Run)
	}
}

func TestGetWorkItem_ShowsOneRunningAgentForAWorkItemWithoutARun(t *testing.T) {
	// Given a session and G-1 at build, admitted 5 minutes before now, with no run yet
	f := newServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Label the button", Body: "No label.",
		Author: "octocat", IssueCreatedAt: admitted.Add(-time.Hour), Station: "build", CreatedAt: admitted,
	})

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it has one agent, build 1, running since the admission
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	want := []agentWire{{Station: "build", Number: 1, Status: "running", StartedAt: "2026-12-16T08:55:00Z"}}
	if diff := cmp.Diff(want, decodeDetail(t, body).Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ListsARetriedAgentOnceWithItsLatestRunsStatus(t *testing.T) {
	// Given a session and G-1 whose run failed and was queued again
	f := newServer(t)
	insertFailedRun(t, f)
	if _, err := f.store.QueueRun(t.Context(), "G", 1, run.Failed, start.Add(-time.Minute)); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it has one agent, implement 1, running since it was queued
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	want := []agentWire{{Station: "implement", Number: 1, Status: "running", StartedAt: "2026-12-16T08:59:00Z"}}
	if diff := cmp.Diff(want, decodeDetail(t, body).Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
}

func TestGetAgent_AnswersTheAgentsRunWithItsEntriesAndEnd(t *testing.T) {
	// Given a session and G-1 that went build → review → build
	f := newServer(t)
	insertBuildReviewBuild(t, f)

	// When getting agent build 1 of g-1
	code, body := getAuthed(t, f, "/api/work-items/g-1/agents/build/1")

	// Then it answers build 1's run with its message and done entries and its end
	if code != http.StatusOK {
		t.Fatalf("GET agent build 1 = %d %q, want 200", code, body)
	}
	want := runWire{
		StartedAt: "2026-12-16T08:40:00Z", EndedAt: "2026-12-16T08:45:00Z", ElapsedSeconds: 300,
		Entries: []map[string]any{
			{"kind": "message", "text": "Building."},
			{"kind": "done", "at": "2026-12-16T08:45:00Z", "text": "built it"},
		},
	}
	if diff := cmp.Diff(want, decodeRun(t, body)); diff != "" {
		t.Errorf("run (-want +got):\n%s", diff)
	}
}

func TestGetAgent_AnswersAnUnknownWorkItemOrAgentWith404(t *testing.T) {
	// Given a session and G-1 that went build → review → build
	f := newServer(t)
	insertBuildReviewBuild(t, f)

	for _, path := range []string{
		"/api/work-items/G-1/agents/build/3",
		"/api/work-items/G-1/agents/nope/1",
		"/api/work-items/G-1/agents/build/x",
		"/api/work-items/G-2/agents/build/1",
		"/api/work-items/nope/agents/build/1",
	} {
		t.Run(path, func(t *testing.T) {
			// When getting the agent
			code, body := getAuthed(t, f, path)

			// Then it answers 404 no such agent
			if code != http.StatusNotFound || !strings.Contains(body, "no such agent") {
				t.Errorf("GET %s = %d %q, want 404 no such agent", path, code, body)
			}
		})
	}
}

func TestGetAgent_AnswersAWaitingRunWithItsQuestionEntryAndNoEnd(t *testing.T) {
	// Given a session and G-1 whose run started 5 minutes before now, asked "Which label?" and waits for the person
	f := newServer(t)
	parkRun(t, f, insertRunningRun(t, f))

	// When getting agent implement 1 of G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1/agents/implement/1")

	// Then it answers the run without an end, its last entry the question
	if code != http.StatusOK {
		t.Fatalf("GET agent implement 1 = %d %q, want 200", code, body)
	}
	want := runWire{
		StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: 300,
		Entries: []map[string]any{
			{
				"kind": "issue", "title": "Label the button", "body": "No label.", "label": "ready",
				"at": "2026-12-16T08:55:00Z",
			},
			{"kind": "question", "text": "Which label?", "at": "2026-12-16T09:00:00Z"},
		},
	}
	if diff := cmp.Diff(want, decodeRun(t, body)); diff != "" {
		t.Errorf("run (-want +got):\n%s", diff)
	}
}
