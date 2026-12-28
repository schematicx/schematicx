package httpapi_test

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// postRetry posts to ref's retry path with a session, and with origin as its Origin when it is set, and returns the
// status.
func postRetry(t *testing.T, f fixture, ref, origin string) int {
	t.Helper()
	path := "/api/work-items/" + ref + "/retry"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// failFirstClaude sets the runner's claude to one that exits 1 on its first call and prints the recorded successful
// stream after calling finish on every later one, counting its calls in a file.
func failFirstClaude(t *testing.T, runner *engine.Runner) {
	t.Helper()
	stream, err := filepath.Abs(filepath.Join("..", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\n" + fakeclaude.Header(t) + "echo call >> '" + calls + "'\n" +
		"if [ \"$(wc -l < '" + calls + "')\" -eq 1 ]; then echo 'first call fails' >&2; exit 1; fi\n" +
		"finish_ok\ncat '" + stream + "'\n"
	runner.ClaudeCommand = filepath.Join(t.TempDir(), "claude")
	fakeclaude.WriteExecutable(t, runner.ClaudeCommand, script)
}

func detailOf(t *testing.T, f fixture) workItemDetailResponse {
	t.Helper()
	status, body := getAuthed(t, f, "/api/work-items/G-1")
	if status != http.StatusOK {
		t.Fatalf("GET G-1 = %d %s, want 200", status, body)
	}
	return decodeDetail(t, body)
}

func entryKinds(d workItemDetailResponse) []string {
	kinds := make([]string, 0, len(d.Run.Entries))
	for _, e := range d.Run.Entries {
		kind, _ := e["kind"].(string)
		kinds = append(kinds, kind)
	}
	return kinds
}

func TestRetryWorkItem_RunsAFailedWorkItemAgainAndShowsOnlyTheNewRunsEntries(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, with a claude that fails only on its first call
	f := newServer(t)
	runner, _ := newStreamRunner(t, f)
	failFirstClaude(t, runner)
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	failed := detailOf(t, f)

	// When retrying G-1 and letting the runner run the new run
	status := postRetry(t, f, "G-1", "")
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}

	// Then the retry answers 204, and G-1 is done with only the new run's entries at a higher seq
	if status != http.StatusNoContent {
		t.Errorf("POST retry = %d, want 204", status)
	}
	d := detailOf(t, f)
	if failed.Status != "failed" || d.Status != "done" {
		t.Errorf("status %s then %s, want failed then done", failed.Status, d.Status)
	}
	if diff := cmp.Diff([]string{factory.KindIssue, factory.KindMessage, factory.KindDone}, entryKinds(d)); diff != "" {
		t.Errorf("entry kinds (-want +got):\n%s", diff)
	}
	if d.Seq <= failed.Seq {
		t.Errorf("seq %d after the retry, want above %d", d.Seq, failed.Seq)
	}
}

func TestRetryWorkItem_ShowsTheRetriedWorkItemRunningWithoutEntriesUntilItStarts(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed
	f := newServer(t)
	runner, _ := newStreamRunner(t, f)
	failFirstClaude(t, runner)
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detailOf(t, f)

	// When retrying G-1 without the runner starting it
	status := postRetry(t, f, "G-1", "")

	// Then G-1 shows running without entries or failure reason, at a higher seq
	d := detailOf(t, f)
	if status != http.StatusNoContent || d.Status != "running" || len(d.Run.Entries) != 0 ||
		d.Run.FailureReason != "" || d.Seq <= before.Seq {
		t.Errorf("POST = %d, then %+v; want 204, then running without entries at a seq above %d", status, d,
			before.Seq)
	}
}

func TestRetryWorkItem_AnswersConflictForARunningOrDoneWorkItemAndStartsNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		given func(t *testing.T, f fixture)
		want  string
	}{
		{name: "done", given: insertDoneRun, want: "done"},
		{name: "running", given: func(t *testing.T, f fixture) {
			insertWorkItem(t, f.store, factory.WorkItem{
				Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
				Ticket: github.Ticket("acme/widgets", github.Issue{
					Number: 7, Author: "octocat", CreatedAt: start,
				}, factory.InProgress),
				Title:   "Label the button",
				Station: "implement", CreatedAt: start,
			})
			if _, _, err := f.store.StartRun(t.Context(), "G", 1, start,
				entry(t, factory.KindIssue, factory.IssueData{Title: "Label the button"}, start)); err != nil {
				t.Fatalf("start run: %v", err)
			}
		}, want: "running"},
		{name: "waiting on a failed spawn", given: insertRunWaitingOnAFailedSpawn, want: "running"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given G-1 whose latest run is the case's
			f := newServer(t)
			tc.given(t, f)
			before := detailOf(t, f)

			// When retrying G-1
			status := postRetry(t, f, "G-1", "")

			// Then it answers 409 and G-1 keeps its status, entries and seq
			if status != http.StatusConflict {
				t.Errorf("POST retry = %d, want 409", status)
			}
			if diff := cmp.Diff(before, detailOf(t, f)); diff != "" || before.Status != tc.want {
				t.Errorf("G-1 status %s, changed (-before +after):\n%s", before.Status, diff)
			}
		})
	}
}

// insertRunWaitingOnAFailedSpawn stores G-1 with a main-line run waiting on its spawns, whose only spawn failed.
func insertRunWaitingOnAFailedSpawn(t *testing.T, f fixture) {
	t.Helper()
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: start,
		}, factory.InProgress),
		Title:   "Label the button",
		Station: "implement", CreatedAt: start,
	})
	ctx := t.Context()
	runID, _, err := f.store.StartRun(ctx, "G", 1, start,
		entry(t, factory.KindIssue, factory.IssueData{Title: "Label the button"}, start))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	spawnID, _, err := f.store.SpawnRun(ctx, runID, "review", "Review it", "Check it.", 0, start)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := f.store.StartQueuedSpawn(ctx, spawnID, start); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	if _, err := f.store.ParkRunOnSpawns(ctx, runID); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	failed := entry(t, factory.KindFailed, factory.EndData{Text: "review broke"}, start)
	if _, _, err := f.store.EndRunWithEntry(ctx, spawnID, failed, factory.RunFailed, "review broke", factory.Finish{},
		start); err != nil {
		t.Fatalf("fail spawn: %v", err)
	}
}

func TestRetryWorkItem_AnswersAnUnknownWorkItemWith404(t *testing.T) {
	t.Parallel()

	// Given no work items
	f := newServer(t)

	// When retrying G-9
	status := postRetry(t, f, "G-9", "")

	// Then it answers 404
	if status != http.StatusNotFound {
		t.Errorf("POST retry = %d, want 404", status)
	}
}

func TestRetryWorkItem_RefusesAForeignOriginWith403AndStartsNothing(t *testing.T) {
	t.Parallel()

	// Given G-1 whose run failed
	f := newServer(t)
	runner, _ := newStreamRunner(t, f)
	failFirstClaude(t, runner)
	if err := runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := detailOf(t, f)

	// When retrying G-1 with a foreign Origin
	status := postRetry(t, f, "G-1", "http://evil.example")

	// Then it answers 403 and G-1 stays failed at the same seq
	if status != http.StatusForbidden {
		t.Errorf("POST retry = %d, want 403", status)
	}
	if d := detailOf(t, f); d.Status != "failed" || d.Seq != before.Seq {
		t.Errorf("G-1 %s at seq %d, want failed at %d", d.Status, d.Seq, before.Seq)
	}
}
