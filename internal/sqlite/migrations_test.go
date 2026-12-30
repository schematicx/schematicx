package sqlite

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// insertRunAtSchema stores a run of G-1 with status, ended unless running, holding one issue entry, in SQL every schema
// since 0005 has, and leaves G-1 at seq 2.
func insertRunAtSchema(t *testing.T, s *Store, status string) int64 {
	t.Helper()
	var runID int64
	err := s.writer.QueryRowContext(t.Context(),
		"INSERT INTO runs (work_item_id, status, started_at, ended_at) "+
			"VALUES ((SELECT id FROM work_items), ?, ?, ?) RETURNING id",
		status, formatTime(admitted), formatTime(admitted)).Scan(&runID)
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(),
		"INSERT INTO run_entries (run_id, seq, kind, data, created_at) VALUES (?, 1, 'issue', '{}', ?)",
		runID, formatTime(admitted)); err != nil {
		t.Fatalf("insert entry: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET seq = 2"); err != nil {
		t.Fatalf("set seq: %v", err)
	}
	return runID
}

func TestRunVisitsMigration_PutsEachEarlierRunAtItsWorkItemsStationAsAgentOne(t *testing.T) {
	// Given a database at migration 0009 holding G-1 at implement with a done run
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 9))
	if err != nil {
		t.Fatalf("open at 0009: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	runID := insertRunAtSchema(t, s, "done")
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then the run is at implement with number 1
	d := detail(t, s)
	if d.Run == nil || d.Run.ID != runID || d.Run.Station != "implement" || d.Run.Number != 1 {
		t.Errorf("run = %+v, want run %d at implement number 1", d.Run, runID)
	}
}

// insertWorkItemAtSchema stores G-1 for acme/widgets#7 in SQL the 0004 schema has, since InsertWorkItem sets columns
// later migrations add.
func insertWorkItemAtSchema(t *testing.T, s *Store) {
	t.Helper()
	w := newWorkItem("g", "acme/widgets", 7, admitted)
	if _, err := s.writer.ExecContext(t.Context(), "INSERT INTO work_items (factory, letter, number, repo, "+
		"issue_number, title, body, author, issue_created_at, station, created_at) "+
		"VALUES (?, 'G', 1, ?, 7, ?, ?, ?, ?, ?, ?)", w.Factory, w.Repo, w.Title, w.Body, w.Ticket.Author,
		formatTime(w.Ticket.CreatedAt), w.Station, formatTime(w.CreatedAt)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
}

// migrationsUpTo is the embedded migrations numbered up to last.
func migrationsUpTo(t *testing.T, last int64) fstest.MapFS {
	t.Helper()
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	fsys := fstest.MapFS{}
	for _, m := range ms {
		if m.version <= last {
			fsys[m.name] = &fstest.MapFile{Data: []byte(m.sql)}
		}
	}
	return fsys
}

func TestQueuedRunsMigration_KeepsTheRunsAndTheirEntries(t *testing.T) {
	// Given a database at migration 0005 holding G-1 with a failed run of one entry
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 5))
	if err != nil {
		t.Fatalf("open at 0005: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	// StartRun and EndRun set columns later migrations add, so the run is stored in SQL the 0005 schema has.
	runID := insertRunAtSchema(t, s, "failed")
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET failure_reason = 'boom' WHERE id = ?",
		runID); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then G-1 still has that failed run with its entry and seq, and a run can be queued after it
	d := detail(t, s)
	if d.Run == nil || d.Run.ID != runID || d.Run.Status != factory.RunFailed || len(d.Entries) != 1 || d.Seq != 2 {
		t.Errorf("detail = %+v, want failed run %d with one entry at seq 2", d, runID)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, factory.RunFailed, admitted); err != nil {
		t.Errorf("queue run: %v", err)
	}
}

func TestRunWaitingMigration_KeepsEveryColumnOfTheRunsAndTheirEntries(t *testing.T) {
	// Given a database at migration 0011 holding G-1 with a done run of one entry that holds every column
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 11))
	if err != nil {
		t.Fatalf("open at 0011: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	runID := insertRunAtSchema(t, s, "done")
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET failure_reason = 'none', input_tokens = 5, "+
		"output_tokens = 6, mcp_token_hash = 'hash', finish_summary = 'Did it.', finish_short = 'did it', "+
		"finish_outcome = 'ok', finish_next = 'end', station = 'review', agent_number = 2 WHERE id = ?",
		runID); err != nil {
		t.Fatalf("fill run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then the run keeps every column, with no session or question, and its entry
	d := detail(t, s)
	want := factory.Run{
		ID: runID, Station: "review", Number: 2, Status: factory.RunDone, FailureReason: "none", StartedAt: admitted,
		EndedAt: admitted, InputTokens: 5, OutputTokens: 6, Provider: "claude",
		Finish: factory.Finish{Summary: "Did it.", Short: "did it", Outcome: "ok", Next: "end"},
	}
	if d.Run == nil {
		t.Fatal("no run after the migration")
	}
	if diff := cmp.Diff(want, *d.Run); diff != "" || len(d.Entries) != 1 {
		t.Errorf("%d entries; run (-want +got):\n%s", len(d.Entries), diff)
	}
	var hash string
	if err := s.reader.QueryRowContext(t.Context(), "SELECT mcp_token_hash FROM runs").Scan(&hash); err != nil ||
		hash != "hash" {
		t.Errorf("mcp_token_hash = %q, %v; want hash", hash, err)
	}
}

func TestUsageMigration_GivesEarlierRunsNoCacheCreationAndKeepsTheirTokens(t *testing.T) {
	// Given a database at migration 0024 holding a done run of G-1 with 5 input, 6 output and 7 cache read tokens
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 24))
	if err != nil {
		t.Fatalf("open at 0024: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	runID := insertRunAtSchema(t, s, "done")
	if _, err := s.writer.ExecContext(t.Context(),
		"UPDATE runs SET input_tokens = 5, output_tokens = 6, cache_read_tokens = 7 WHERE id = ?", runID); err != nil {
		t.Fatalf("fill run: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then the run has no cache creation tokens and keeps its other tokens
	r := detail(t, s).Run
	if r == nil {
		t.Fatal("no run after the migration")
	}
	got := [4]int64{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheCreationTokens}
	if diff := cmp.Diff([4]int64{5, 6, 7, 0}, got); diff != "" {
		t.Errorf("input, output, cache read, cache creation (-want +got):\n%s", diff)
	}
}

func TestUsageMigration_RefusesAPullRequestSizeOutOfRange(t *testing.T) {
	tests := []struct {
		name         string
		number       int64
		changedLines int64
	}{
		{name: "number 0", number: 0, changedLines: 10},
		{name: "changed lines -1", number: 7, changedLines: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a database with every migration
			s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

			// When inserting a pull request size with the number and changed lines
			_, err := s.writer.ExecContext(t.Context(), "INSERT INTO pull_request_sizes "+
				"(repo, number, merge_commit, title, merged_at, changed_lines) VALUES ('acme/widgets', ?, 'abc', 'T', ?, ?)",
				tt.number, formatTime(admitted), tt.changedLines)

			// Then the database refuses it by its check
			if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
				t.Errorf("insert of number %d with %d changed lines: %v, want a failed CHECK", tt.number, tt.changedLines, err)
			}
		})
	}
}

func TestHeldAtMigration_StartsAHoldNoEarlierThanTheMigration(t *testing.T) {
	// Given a database at migration 0036 holding G-1 for a person's approval by a run that ended at admitted
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 36))
	if err != nil {
		t.Fatalf("open at 0036: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	runID := insertRunAtSchema(t, s, "done")
	if _, err := s.writer.ExecContext(t.Context(),
		"UPDATE work_items SET wait_for = 'person_approval', wait_run_id = ?", runID); err != nil {
		t.Fatalf("hold: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	migrated := time.Now().UTC()
	s, _ = openFS(t, path, migrationFiles)

	// Then G-1's hold began no earlier than the migration, as the move into its station may have come after admitted
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0].HeldAt.Before(migrated) {
		t.Errorf("waits = %+v, want one held no earlier than %s", waits, migrated)
	}
}

// insertItemAt0041 stores the work item G-number for acme/widgets#issue at station, issue 0 being a scheduled item, in
// SQL the 0041 schema has, and returns its id.
func insertItemAt0041(t *testing.T, s *Store, number, issue int, station string, ended bool) int64 {
	t.Helper()
	var scheduledBy any
	author, issueCreated := "octocat", formatTime(admitted.Add(-time.Hour))
	if issue == 0 {
		scheduledBy, author, issueCreated = station, "", formatTime(admitted)
	}
	var id int64
	err := s.writer.QueryRowContext(t.Context(), "INSERT INTO work_items (factory, letter, number, repo, "+
		"issue_number, title, body, author, issue_created_at, station, created_at, scheduled_by, ended) "+
		"VALUES ('gizmo', 'G', ?, 'acme/widgets', ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id",
		number, issue, "Title "+strconv.Itoa(number), "Body "+strconv.Itoa(number), author, issueCreated, station,
		formatTime(admitted), scheduledBy, ended).Scan(&id)
	if err != nil {
		t.Fatalf("insert G-%d: %v", number, err)
	}
	return id
}

// insertRunAt0041 stores a run of the work item id at station with status, in SQL the 0041 schema has.
func insertRunAt0041(t *testing.T, s *Store, workItemID int64, station, status, finishNext string) int64 {
	t.Helper()
	var endedAt any
	if status != "running" {
		endedAt = formatTime(admitted.Add(time.Minute))
	}
	var id int64
	err := s.writer.QueryRowContext(t.Context(), "INSERT INTO runs (work_item_id, status, started_at, ended_at, "+
		"station, agent_number, finish_next) VALUES (?, ?, ?, ?, ?, 1, ?) RETURNING id",
		workItemID, status, formatTime(admitted), endedAt, station, finishNext).Scan(&id)
	if err != nil {
		t.Fatalf("insert run of %d: %v", workItemID, err)
	}
	return id
}

func TestTicketsMigration_MovesEachIssueToAGitHubTicketAndKeepsRunsAndWaits(t *testing.T) {
	// Given a database at migration 0041 holding G-1 for #7 with a running run, G-2 for #8 held for a person's
	// approval by its done run, G-3 for #9 ended, and G-4 made by the schedule of sweep
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 41))
	if err != nil {
		t.Fatalf("open at 0041: %v", err)
	}
	running := insertItemAt0041(t, s, 1, 7, "implement", false)
	runningRun := insertRunAt0041(t, s, running, "implement", "running", "")
	waiting := insertItemAt0041(t, s, 2, 8, "approve", false)
	waitRun := insertRunAt0041(t, s, waiting, "implement", "done", "approve")
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET wait_for = 'person_approval', "+
		"wait_next = 'merge', wait_outcome = 'approved', wait_run_id = ?, held_at = ? WHERE id = ?",
		waitRun, "2026-12-16T10:01:00.000000000Z", waiting); err != nil {
		t.Fatalf("hold G-2: %v", err)
	}
	ended := insertItemAt0041(t, s, 3, 9, "merge", true)
	endedRun := insertRunAt0041(t, s, ended, "merge", "done", "end")
	scheduled := insertItemAt0041(t, s, 4, 0, "sweep", false)
	scheduledRun := insertRunAt0041(t, s, scheduled, "sweep", "queued", "")
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then each issue's work item reads back with a github ticket of the old issue, the scheduled one with none, each
	// keeping its latest run, and G-2 keeping its wait
	items, err := s.ListWorkItemsWithRuns(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	type itemRun struct {
		Ref     string
		Ticket  *factory.Ticket
		Title   string
		RunID   int64
		Status  factory.Status
		WaitFor string
	}
	got := make([]itemRun, 0, len(items))
	for _, it := range items {
		got = append(got, itemRun{it.Item.Ref(), it.Item.Ticket, it.Item.Title, it.Run.ID, it.Run.Status, it.WaitFor})
	}
	issueTicket := func(issue int, title, text string, state factory.State) *factory.Ticket {
		return &factory.Ticket{
			Tracker: "github", Key: "acme/widgets#" + strconv.Itoa(issue),
			URL:   "https://github.com/acme/widgets/issues/" + strconv.Itoa(issue),
			Title: title, Text: text, Author: "octocat", CreatedAt: admitted.Add(-time.Hour), State: state,
		}
	}
	want := []itemRun{
		{"G-4", nil, "Title 4", scheduledRun, factory.RunQueued, ""},
		{"G-3", issueTicket(9, "Title 3", "Body 3", factory.Done), "Title 3", endedRun, factory.RunDone, ""},
		{"G-2", issueTicket(8, "Title 2", "Body 2", factory.InProgress), "Title 2", waitRun, factory.RunDone, "person_approval"},
		{"G-1", issueTicket(7, "Title 1", "Body 1", factory.InProgress), "Title 1", runningRun, factory.RunRunning, ""},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil {
		t.Fatalf("list waits: %v", err)
	}
	type wait struct {
		RunID                  int64
		Ref                    string
		Issue                  int
		WaitFor, Next, Outcome string
	}
	gotWaits := make([]wait, 0, len(waits))
	for _, w := range waits {
		gotWaits = append(gotWaits, wait{
			w.RunID, w.Item.Ref(), github.IssueNumber(w.Item.Ticket), w.WaitFor, w.Next, w.Outcome,
		})
	}
	wantWaits := []wait{{waitRun, "G-2", 8, "person_approval", "merge", "approved"}}
	if diff := cmp.Diff(wantWaits, gotWaits); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
}

func TestJobActionsMigration_KeepsTheTurnJobsAsTurns(t *testing.T) {
	// Given a database at migration 0047 holding a running run of G-1 with a taken turn job
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 47))
	if err != nil {
		t.Fatalf("open at 0047: %v", err)
	}
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatal(err)
	}
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatal(err)
	}
	var jobID int64
	if err := s.writer.QueryRowContext(t.Context(), "INSERT INTO jobs (run_id, request, holder, lease_until, "+
		"last_report, created_at) VALUES (?, '{\"RunID\":1}', 'local', ?, 2, ?) RETURNING id", runID,
		formatLease(admitted), formatTime(admitted)).Scan(&jobID); err != nil {
		t.Fatalf("insert job: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then the job is kept as a turn with every column
	got, err := s.Job(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	want := factory.Job{
		ID: jobID, RunID: runID, Kind: factory.JobTurn, Request: []byte(`{"RunID":1}`), Holder: "local",
		LeaseUntil: admitted, LastReport: 2,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("job (-want +got):\n%s", diff)
	}
}
