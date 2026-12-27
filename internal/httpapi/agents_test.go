package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// agentWire mirrors AgentWire in web/src/types.ts.
type agentWire struct {
	Station   string      `json:"station"`
	Number    int         `json:"number"`
	Status    string      `json:"status"`
	StartedAt string      `json:"startedAt"`
	EndedAt   string      `json:"endedAt,omitempty"`
	Outcome   string      `json:"outcome,omitempty"`
	Short     string      `json:"short,omitempty"`
	Parent    *parentWire `json:"parent,omitempty"`
	Title     string      `json:"title,omitempty"`
	Provider  string      `json:"provider"`
}

// parentWire mirrors the parent field of AgentWire in web/src/types.ts.
type parentWire struct {
	Station string `json:"station"`
	Number  int    `json:"number"`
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
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "build", CreatedAt: admitted,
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
		if _, _, _, err := f.store.FinishRunAndMove(t.Context(), runID, done, finish, run.Arrival{Station: finish.Next}, at); err != nil {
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
	t.Parallel()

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
			EndedAt: "2026-12-16T08:45:00Z", Outcome: "built", Short: "built it", Provider: "claude",
		},
		{
			Station: "review", Number: 1, Status: "done", StartedAt: "2026-12-16T08:46:00Z",
			EndedAt: "2026-12-16T08:50:00Z", Outcome: "changes", Short: "needs tests", Provider: "claude",
		},
		{Station: "build", Number: 2, Status: "running", StartedAt: "2026-12-16T08:51:00Z", Provider: "claude"},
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
	t.Parallel()

	// Given a session and G-1 at build, admitted 5 minutes before now, with no run yet
	f := newServer(t)
	admitted := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "build", CreatedAt: admitted,
	})

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then it has one agent, build 1, running since the admission
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	want := []agentWire{{Station: "build", Number: 1, Status: "running", StartedAt: "2026-12-16T08:55:00Z", Provider: "claude"}}
	if diff := cmp.Diff(want, decodeDetail(t, body).Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
}

func TestGetWorkItem_ListsARetriedAgentOnceWithItsLatestRunsStatus(t *testing.T) {
	t.Parallel()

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
	want := []agentWire{{Station: "implement", Number: 1, Status: "running", StartedAt: "2026-12-16T08:59:00Z", Provider: "claude"}}
	if diff := cmp.Diff(want, decodeDetail(t, body).Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
}

func TestGetAgent_AnswersTheAgentsRunWithItsEntriesAndEnd(t *testing.T) {
	t.Parallel()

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
		StartedAt: "2026-12-16T08:40:00Z", EndedAt: "2026-12-16T08:45:00Z", ElapsedSeconds: 300, Provider: "claude",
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
	t.Parallel()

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
			t.Parallel()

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
	t.Parallel()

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
		StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: 300, Provider: "claude",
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

// insertBuildWithTwoReviews stores G-1 at build, whose build 1 started 10 minutes before now and spawned review 1,
// "Review the API", and review 2, "Review the UI", 8 minutes before now. Review 1 started 7 minutes before now and
// said "Reviewing the API."; review 2 is queued. It answers the ids of build 1, review 1 and review 2.
func insertBuildWithTwoReviews(t *testing.T, f fixture) (build, review1, review2 int64) {
	t.Helper()
	admitted := start.Add(-11 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: admitted.Add(-time.Hour),
		}, ticket.InProgress),
		Title: "Label the button", Body: "No label.",
		Station: "build", CreatedAt: admitted,
	})
	building := start.Add(-10 * time.Minute)
	build, _, err := f.store.StartRun(t.Context(), "G", 1, building,
		entry(t, run.KindMessage, run.MessageData{Text: "Building."}, building))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawned := start.Add(-8 * time.Minute)
	if review1, _, err = f.store.SpawnRun(t.Context(), build, "review", "Review the API", "Check it.", spawned); err != nil {
		t.Fatalf("spawn review 1: %v", err)
	}
	if review2, _, err = f.store.SpawnRun(t.Context(), build, "review", "Review the UI", "Check it.", spawned); err != nil {
		t.Fatalf("spawn review 2: %v", err)
	}
	startSpawn(t, f, review1, start.Add(-7*time.Minute), "Reviewing the API.")
	return build, review1, review2
}

// startSpawn moves the queued spawned run runID to running at at and stores the message text in it.
func startSpawn(t *testing.T, f fixture, runID int64, at time.Time, text string) {
	t.Helper()
	if err := f.store.StartQueuedSpawn(t.Context(), runID, at); err != nil {
		t.Fatalf("start spawn %d: %v", runID, err)
	}
	if _, err := f.store.AddRunEntry(t.Context(), runID, entry(t, run.KindMessage, run.MessageData{Text: text}, at)); err != nil {
		t.Fatalf("add entry to spawn %d: %v", runID, err)
	}
}

func TestGetWorkItem_ListsSpawnedAgentsWithTheirParentTitleAndQueuedStatus(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 spawned review 1, running, and review 2, queued
	f := newServer(t)
	insertBuildWithTwoReviews(t, f)

	// When getting G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1")

	// Then the agents are build 1 without a parent, then both reviews with build 1 as parent, their titles and statuses
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	build1 := &parentWire{Station: "build", Number: 1}
	want := []agentWire{
		{Station: "build", Number: 1, Status: "running", StartedAt: "2026-12-16T08:50:00Z", Provider: "claude"},
		{
			Station: "review", Number: 1, Status: "running", StartedAt: "2026-12-16T08:53:00Z",
			Parent: build1, Title: "Review the API", Provider: "claude",
		},
		{
			Station: "review", Number: 2, Status: "queued", StartedAt: "2026-12-16T08:52:00Z",
			Parent: build1, Title: "Review the UI", Provider: "claude",
		},
	}
	if diff := cmp.Diff(want, decodeDetail(t, body).Agents); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
}

func TestGetAgent_AnswersASpawnedAgentsRunWithItsEntries(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 spawned two reviews, review 2 started 6 minutes before now with a message
	f := newServer(t)
	_, _, review2 := insertBuildWithTwoReviews(t, f)
	startSpawn(t, f, review2, start.Add(-6*time.Minute), "Reviewing the UI.")

	// When getting agent review 2 of G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1/agents/review/2")

	// Then it answers review 2's run with its message
	if code != http.StatusOK {
		t.Fatalf("GET agent review 2 = %d %q, want 200", code, body)
	}
	want := runWire{
		StartedAt: "2026-12-16T08:54:00Z", ElapsedSeconds: 360, Provider: "claude",
		Entries: []map[string]any{{"kind": "message", "text": "Reviewing the UI."}},
	}
	if diff := cmp.Diff(want, decodeRun(t, body)); diff != "" {
		t.Errorf("run (-want +got):\n%s", diff)
	}
}

func TestGetAgent_AnswersAnUnknownSpawnNumberWith404(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose build 1 spawned reviews 1 and 2
	f := newServer(t)
	insertBuildWithTwoReviews(t, f)

	// When getting agent review 3 of G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1/agents/review/3")

	// Then it answers 404 no such agent
	if code != http.StatusNotFound || !strings.Contains(body, "no such agent") {
		t.Errorf("GET agent review 3 = %d %q, want 404 no such agent", code, body)
	}
}

func TestGetAgent_AnswersTheProviderAndModelOfACodexRun(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 whose implement 1 runs on codex with the model gpt-5
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetRunProvider(t.Context(), runID, "codex", "gpt-5"); err != nil {
		t.Fatalf("set run provider: %v", err)
	}

	// When getting agent implement 1 of G-1
	code, body := getAuthed(t, f, "/api/work-items/G-1/agents/implement/1")

	// Then the run carries codex and gpt-5
	if code != http.StatusOK {
		t.Fatalf("GET agent implement 1 = %d %q, want 200", code, body)
	}
	got := decodeRun(t, body)
	if got.Provider != "codex" || got.Model != "gpt-5" {
		t.Errorf("provider, model = %q, %q, want codex, gpt-5", got.Provider, got.Model)
	}
}
