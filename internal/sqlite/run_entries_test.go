package sqlite

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// storedEntries are entries of every kind in the column values and JSON that the store has written for them.
var storedEntries = []struct {
	kind string
	data string
}{
	{"issue", `{"title":"Add a widget","body":"It spins.","label":"implement","at":"2026-01-02T03:04:05Z"}`},
	{"handoff", `{"from":"Plan","at":"2026-01-02T03:04:05Z","text":"Planned it.","outcome":"ready",` +
		`"earlier":["Plan (1): planned"],"conflict":12}`},
	{"message", `{"text":"Looking at the code."}`},
	{"tools", `{"tools":[{"name":"Read","arg":"main.go","detail":"package main","state":"ok"}]}`},
	{"report", `{"text":"Halfway there."}`},
	{"question", `{"text":"Which colour?","at":"2026-01-02T03:04:05Z"}`},
	{"reply", `{"text":"Blue.","at":"2026-01-02T03:04:05Z"}`},
	{"event", `{"event":"skipped","pr":12,"at":"2026-01-02T03:04:05Z","unreported":true,"station":"Review",` +
		`"head":"abc123"}`},
	{"subissue", `{"action":"planned","number":8,"title":"Part one","at":"2026-01-02T03:04:05Z"}`},
	{"comment", `{"pr":12,"text":"Fixed.","at":"2026-01-02T03:04:05Z","thread":"main.go:3","thread_id":"PRRT_1"}`},
	{"done", `{"at":"2026-01-02T03:04:05Z","text":"All good.","outcome":"ready","next":"Review"}`},
	{"failed", `{"at":"2026-01-02T03:04:05Z","text":"claude exited 1"}`},
}

func TestRunEntries_ReadTheSameAsBeforeTheMove(t *testing.T) {
	// Given G-1 with a running main-line run and a done spawned run holding an entry of every kind, stored as raw SQL
	s := openRunStore(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ended := at.Add(time.Hour)
	var spawnerID, runID int64
	err := s.writer.QueryRowContext(t.Context(),
		"INSERT INTO runs (work_item_id, status, started_at, ended_at, station, agent_number) "+
			"VALUES ((SELECT id FROM work_items), 'running', ?, NULL, 'Build', 1) RETURNING id",
		formatTime(at)).Scan(&spawnerID)
	if err != nil {
		t.Fatalf("insert spawner: %v", err)
	}
	err = s.writer.QueryRowContext(t.Context(),
		"INSERT INTO runs (work_item_id, status, failure_reason, started_at, ended_at, input_tokens, output_tokens, "+
			"cache_read_tokens, cache_creation_tokens, provider, model, finish_summary, finish_short, finish_outcome, "+
			"finish_next, reviewed_head, station, agent_number, session_id, question, waits_on_spawns, "+
			"parent_run_id, parent_station, parent_number, spawn_title, depth) "+
			"VALUES ((SELECT id FROM work_items), 'done', '', ?, ?, 10, 20, 30, 40, 'claude', 'opus', "+
			"'Did it.\nNext: **Review**', 'did it', 'ready', 'Review', 'abc123', 'Implement', 2, 'sess-1', "+
			"'Which colour?', 0, ?, 'Build', 1, 'Part one', 1) RETURNING id",
		formatTime(at), formatTime(ended), spawnerID).Scan(&runID)
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	for i, e := range storedEntries {
		if _, err := s.writer.ExecContext(t.Context(),
			"INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (?, ?, ?, ?, ?)",
			runID, i+1, e.kind, e.data, formatTime(at)); err != nil {
			t.Fatalf("insert %s entry: %v", e.kind, err)
		}
	}

	// When reading the runs of G-1 and the spawned run's entries
	runs, err := s.Runs(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	entries, err := s.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("entries: %v", err)
	}

	// Then they equal the runs and entries the data describes, each entry's data as its typed value encodes it
	wantRuns := []factory.Run{
		{ID: spawnerID, Station: "Build", Number: 1, Status: factory.RunRunning, StartedAt: at, Provider: "claude"},
		{
			ID: runID, Station: "Implement", Number: 2, Status: factory.RunDone, StartedAt: at, EndedAt: ended,
			InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheCreationTokens: 40,
			Provider: "claude", Model: "opus",
			Finish: factory.Finish{
				Summary: "Did it.\nNext: **Review**", Short: "did it", Outcome: "ready", Next: "Review",
				ReviewedHead: "abc123",
			},
			SessionID: "sess-1", Question: "Which colour?",
			SpawnedBy: &factory.SpawnedBy{RunID: spawnerID, Station: "Build", Number: 1}, SpawnTitle: "Part one", Depth: 1,
		},
	}
	if diff := cmp.Diff(wantRuns, runs); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	stamp := formatTime(at)
	typed := []struct {
		kind string
		data any
	}{
		{factory.KindIssue, factory.IssueData{Title: "Add a widget", Body: "It spins.", Label: "implement", At: stamp}},
		{factory.KindHandoff, factory.HandoffData{
			From: "Plan", At: stamp, Text: "Planned it.", Outcome: "ready", Earlier: []string{"Plan (1): planned"},
			Conflict: 12,
		}},
		{factory.KindMessage, factory.MessageData{Text: "Looking at the code."}},
		{factory.KindTools, factory.ToolsData{Tools: []factory.ToolCall{
			{Name: "Read", Arg: "main.go", Detail: "package main", State: factory.ToolOK},
		}}},
		{factory.KindReport, factory.ReportData{Text: "Halfway there."}},
		{factory.KindQuestion, factory.QuestionData{Text: "Which colour?", At: stamp}},
		{factory.KindReply, factory.ReplyData{Text: "Blue.", At: stamp}},
		{factory.KindEvent, factory.EventData{
			Event: factory.EventSkipped, PR: 12, At: stamp, Unreported: true, Station: "Review", Head: "abc123",
		}},
		{factory.KindSubissue, factory.SubissueData{Action: factory.SubissuePlanned, Number: 8, Title: "Part one", At: stamp}},
		{factory.KindComment, factory.CommentData{
			PR: 12, Text: "Fixed.", At: stamp, Thread: "main.go:3", ThreadID: "PRRT_1",
		}},
		{factory.KindDone, factory.EndData{At: stamp, Text: "All good.", Outcome: "ready", Next: "Review"}},
		{factory.KindFailed, factory.EndData{At: stamp, Text: "claude exited 1"}},
	}
	wantEntries := make([]factory.Entry, 0, len(typed))
	for i, e := range typed {
		entry, err := factory.NewEntry(e.kind, e.data, at)
		if err != nil {
			t.Fatalf("new %s entry: %v", e.kind, err)
		}
		entry.Seq = int64(i + 1)
		wantEntries = append(wantEntries, entry)
	}
	if diff := cmp.Diff(wantEntries, entries); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
	for i, e := range entries {
		if string(e.Data) != storedEntries[i].data {
			t.Errorf("%s data = %s, want %s unchanged", e.Kind, e.Data, storedEntries[i].data)
		}
	}
}

func TestWorkItemEntries_ReadsOnlyTheKindAcrossRunsOldestRunFirst(t *testing.T) {
	// Given G-1 with two runs, each with a message and a subissue entry, the later run's stored first
	s := openRunStore(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ids := make([]int64, 2)
	for i := range ids {
		if err := s.writer.QueryRowContext(t.Context(),
			"INSERT INTO runs (work_item_id, status, started_at, station, agent_number) "+
				"VALUES ((SELECT id FROM work_items), 'done', ?, 'Build', ?) RETURNING id",
			formatTime(at), i+1).Scan(&ids[i]); err != nil {
			t.Fatalf("insert run: %v", err)
		}
	}
	for _, run := range []int64{ids[1], ids[0]} {
		for seq, kind := range []string{"message", "subissue"} {
			data := fmt.Sprintf(`{"action":"planned","number":%d,"title":"Part","at":"2026-01-02T03:04:05Z"}`, run)
			if _, err := s.writer.ExecContext(t.Context(),
				"INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (?, ?, ?, ?, ?)",
				run, seq+1, kind, data, formatTime(at)); err != nil {
				t.Fatalf("insert entry: %v", err)
			}
		}
	}

	// When reading G-1's subissue entries
	entries, err := s.WorkItemEntries(t.Context(), "g", 1, factory.KindSubissue)
	if err != nil {
		t.Fatalf("work item entries: %v", err)
	}

	// Then they are the two subissue entries, the earlier run's first
	var got []string
	for _, e := range entries {
		got = append(got, e.Kind+" "+string(e.Data))
	}
	want := []string{
		fmt.Sprintf(`subissue {"action":"planned","number":%d,"title":"Part","at":"2026-01-02T03:04:05Z"}`, ids[0]),
		fmt.Sprintf(`subissue {"action":"planned","number":%d,"title":"Part","at":"2026-01-02T03:04:05Z"}`, ids[1]),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
}
