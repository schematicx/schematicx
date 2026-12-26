package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

var admitted = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func newWorkItem(factory, repo string, issue int, created time.Time) workitem.WorkItem {
	return workitem.WorkItem{
		Factory: factory,
		Letter:  strings.ToUpper(factory),
		Repo:    repo,
		Ticket: github.Ticket(repo, github.Issue{
			Number: issue, Title: "Issue title", Body: "Issue body", Author: "octocat", CreatedAt: created.Add(-time.Hour),
		}, ticket.InProgress),
		Title:     "Issue title",
		Body:      "Issue body",
		Station:   "implement",
		CreatedAt: created,
	}
}

func countWorkItems(t *testing.T, s *Store) int {
	t.Helper()
	var rows int
	if err := s.reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM work_items").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	return rows
}

func TestInsertWorkItem_NumbersEachFactoryFromOne(t *testing.T) {
	// Given a freshly migrated database
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)

	// When inserting two work items for factory g and one for factory h
	var got []int
	for i, factory := range []string{"g", "g", "h"} {
		n, err := s.InsertWorkItem(t.Context(), newWorkItem(factory, "acme/widgets", i+1, admitted))
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
		got = append(got, n)
	}

	// Then the numbers are 1, 2 and 1
	if diff := cmp.Diff([]int{1, 2, 1}, got); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func TestInsertWorkItem_RefusesTheSameRepoAndIssueTwice(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// When inserting acme/widgets#7 again
	_, err := s.InsertWorkItem(t.Context(), newWorkItem("h", "acme/widgets", 7, admitted))

	// Then it fails and one row remains
	if err == nil {
		t.Error("second insert succeeded, want an error")
	}
	if rows := countWorkItems(t, s); rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}

func TestInsertWorkItem_NeverReusesANumberAfterItsRowIsGone(t *testing.T) {
	// Given factory g's work item 1, deleted
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 1, admitted)); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "DELETE FROM work_items"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// When inserting another work item for g
	n, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 2, admitted))
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}

	// Then its number is 2
	if n != 2 {
		t.Errorf("number = %d, want 2", n)
	}
}

func TestInsertWorkItem_GoesOnCountingALetterThatMovesToAnotherFactory(t *testing.T) {
	// Given work item G-1 of factory gizmo, whose letter G then goes to factory gauge
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	gizmo := newWorkItem("gizmo", "acme/widgets", 1, admitted)
	gizmo.Letter = "G"
	if _, err := s.InsertWorkItem(t.Context(), gizmo); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	gauge := newWorkItem("gauge", "acme/widgets", 2, admitted.Add(time.Minute))
	gauge.Letter = "g"

	// When inserting gauge's first work item and listing them all
	if _, err := s.InsertWorkItem(t.Context(), gauge); err != nil {
		t.Fatalf("second insert: %v", err)
	}
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then gauge's is G-2 and gizmo's keeps G-1
	var refs []string
	for _, w := range items {
		refs = append(refs, w.Ref())
	}
	if diff := cmp.Diff([]string{"G-2", "G-1"}, refs); diff != "" {
		t.Errorf("references (-want +got):\n%s", diff)
	}
}

func TestHasWorkItem_FindsTheRepoSpelledInAnotherCase(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When asking for Acme/Widgets#7
	found, err := s.HasWorkItem(t.Context(), "github", "Acme/Widgets#7")

	// Then it is found
	if err != nil || !found {
		t.Errorf("HasWorkItem = %t, %v; want true, nil", found, err)
	}
}

func TestHasWorkItem_FindsOnlyTheStoredRepoAndIssue(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When asking for it, another issue and another repo
	stored, errStored := s.HasWorkItem(t.Context(), "github", "acme/widgets#7")
	otherIssue, errIssue := s.HasWorkItem(t.Context(), "github", "acme/widgets#8")
	otherRepo, errRepo := s.HasWorkItem(t.Context(), "github", "acme/gadgets#7")

	// Then only the stored one is found
	for _, err := range []error{errStored, errIssue, errRepo} {
		if err != nil {
			t.Fatalf("has work item: %v", err)
		}
	}
	if !stored || otherIssue || otherRepo {
		t.Errorf("stored, other issue, other repo = %t, %t, %t; want true, false, false", stored, otherIssue, otherRepo)
	}
}

func TestListWorkItems_ReturnsEveryFieldNewestFirst(t *testing.T) {
	// Given a work item admitted at 10:00 and one admitted at 11:00
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	older := newWorkItem("g", "acme/widgets", 1, admitted)
	newer := newWorkItem("h", "acme/gadgets", 2, admitted.Add(time.Hour))
	for _, w := range []workitem.WorkItem{older, newer} {
		if _, err := s.InsertWorkItem(t.Context(), w); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	// When listing work items
	got, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then both come back numbered, the 11:00 one first
	older.Number, newer.Number = 1, 1
	if diff := cmp.Diff([]workitem.WorkItem{newer, older}, got); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_OrdersTheSameAdmissionTimeByInsertion(t *testing.T) {
	// Given two work items admitted at the same second
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	for issue := 1; issue <= 2; issue++ {
		if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", issue, admitted)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	// When listing work items
	got, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then the later insert comes first
	var numbers []int
	for _, w := range got {
		numbers = append(numbers, w.Number)
	}
	if diff := cmp.Diff([]int{2, 1}, numbers); diff != "" {
		t.Errorf("numbers (-want +got):\n%s", diff)
	}
}

func scheduledItem(station, repo string) workitem.WorkItem {
	w := newWorkItem("g", repo, 0, admitted)
	w.Ticket, w.Title, w.Body, w.ScheduledBy = nil, "Sweep stale branches", "", station
	return w
}

func insertScheduled(t *testing.T, s *Store, station, repo string) int {
	t.Helper()
	n, err := s.InsertWorkItem(t.Context(), scheduledItem(station, repo))
	if err != nil {
		t.Fatalf("insert item scheduled by %s on %s: %v", station, repo, err)
	}
	return n
}

func hasOpenScheduled(t *testing.T, s *Store, station, repo string) bool {
	t.Helper()
	open, err := s.HasOpenScheduled(t.Context(), "g", station, repo)
	if err != nil {
		t.Fatalf("HasOpenScheduled %s %s: %v", station, repo, err)
	}
	return open
}

func startRun(t *testing.T, s *Store, number int) int64 {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "g", number, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run of G-%d: %v", number, err)
	}
	return runID
}

func finishToEnd(t *testing.T, s *Store, runID int64) {
	t.Helper()
	_, _, _, err := s.FinishRunAndMove(t.Context(), runID, newEntry(t, run.KindDone), run.Finish{Next: run.End},
		run.Arrival{Station: run.End}, admitted)
	if err != nil {
		t.Fatalf("finish run %d to end: %v", runID, err)
	}
}

func failRun(t *testing.T, s *Store, runID int64) {
	t.Helper()
	if _, err := s.EndRun(t.Context(), runID, run.Failed, "boom", admitted); err != nil {
		t.Fatalf("fail run %d: %v", runID, err)
	}
}

func TestInsertWorkItem_StoresTwoScheduledItemsOnOneRepo(t *testing.T) {
	// Given a stored item sweep scheduled on acme/widgets
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	insertScheduled(t, s, "sweep", "acme/widgets")

	// When inserting a second one on the same repo
	if _, err := s.InsertWorkItem(t.Context(), scheduledItem("sweep", "acme/widgets")); err != nil {
		t.Fatalf("second insert: %v", err)
	}

	// Then both are stored
	if rows := countWorkItems(t, s); rows != 2 {
		t.Errorf("rows = %d, want 2", rows)
	}
}

func TestInsertWorkItem_StillRefusesTheSameIssueInTheRepoSpelledInAnotherCase(t *testing.T) {
	// Given a stored work item for acme/widgets#7
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// When inserting Acme/Widgets#7
	_, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "Acme/Widgets", 7, admitted))

	// Then it fails and one row remains
	if err == nil {
		t.Error("second insert succeeded, want an error")
	}
	if rows := countWorkItems(t, s); rows != 1 {
		t.Errorf("rows = %d, want 1", rows)
	}
}

func TestListWorkItems_ReadsAScheduledItemBackWithNoIssue(t *testing.T) {
	// Given an item sweep scheduled on acme/widgets
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	insertScheduled(t, s, "sweep", "acme/widgets")

	// When listing work items
	got, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then it comes back scheduled by sweep without a ticket
	if len(got) != 1 || got[0].ScheduledBy != "sweep" || got[0].Ticket != nil {
		t.Errorf("work items = %+v, want one scheduled by sweep without a ticket", got)
	}
}

func TestHasOpenScheduled_IsOpenUntilTheLatestItemReachesEnd(t *testing.T) {
	cases := []struct {
		name  string
		given func(t *testing.T, s *Store)
		want  bool
	}{
		{"no item scheduled", func(*testing.T, *Store) {}, false},
		{"waiting for its first run", func(t *testing.T, s *Store) {
			insertScheduled(t, s, "sweep", "acme/widgets")
		}, true},
		{"running", func(t *testing.T, s *Store) {
			startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets"))
		}, true},
		{"failed", func(t *testing.T, s *Store) {
			failRun(t, s, startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets")))
		}, true},
		{"queued after a failure", func(t *testing.T, s *Store) {
			n := insertScheduled(t, s, "sweep", "acme/widgets")
			failRun(t, s, startRun(t, s, n))
			if _, err := s.QueueRun(t.Context(), "g", n, run.Failed, admitted); err != nil {
				t.Fatalf("queue run: %v", err)
			}
		}, true},
		{"held at a wait station whose exit is end", func(t *testing.T, s *Store) {
			runID := startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets"))
			if _, _, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, run.KindDone),
				run.Finish{Next: run.End}, "pr_merged", admitted); err != nil {
				t.Fatalf("finish and hold: %v", err)
			}
		}, true},
		{"past a wait station whose exit is end", func(t *testing.T, s *Store) {
			runID := startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets"))
			if _, _, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, run.KindDone),
				run.Finish{Next: run.End}, "pr_merged", admitted); err != nil {
				t.Fatalf("finish and hold: %v", err)
			}
			if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), run.Arrival{Station: run.End},
				admitted); err != nil {
				t.Fatalf("settle wait: %v", err)
			}
		}, false},
		{"at end", func(t *testing.T, s *Store) {
			finishToEnd(t, s, startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets")))
		}, false},
		{"an earlier item open, the latest at end", func(t *testing.T, s *Store) {
			insertScheduled(t, s, "sweep", "acme/widgets")
			finishToEnd(t, s, startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets")))
		}, false},
		{"an earlier item at end, the latest open", func(t *testing.T, s *Store) {
			finishToEnd(t, s, startRun(t, s, insertScheduled(t, s, "sweep", "acme/widgets")))
			insertScheduled(t, s, "sweep", "acme/widgets")
		}, true},
		{"open on the repo spelled in another case", func(t *testing.T, s *Store) {
			insertScheduled(t, s, "sweep", "Acme/Widgets")
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given the item sweep scheduled on acme/widgets in the case's state
			s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
			c.given(t, s)

			// When asking whether sweep has an open item on acme/widgets
			got := hasOpenScheduled(t, s, "sweep", "acme/widgets")

			// Then the answer is the case's
			if got != c.want {
				t.Errorf("HasOpenScheduled = %t, want %t", got, c.want)
			}
		})
	}
}

func TestHasOpenScheduled_LeavesOtherStationsRepoAndIssueItemsOut(t *testing.T) {
	// Given open items sweep scheduled on acme/gadgets and tidy scheduled on acme/widgets, and an open issue item
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	insertScheduled(t, s, "sweep", "acme/gadgets")
	insertScheduled(t, s, "tidy", "acme/widgets")
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert issue item: %v", err)
	}

	// When asking whether sweep has an open item on acme/widgets
	got := hasOpenScheduled(t, s, "sweep", "acme/widgets")

	// Then it has none
	if got {
		t.Error("HasOpenScheduled = true, want false")
	}
}

func TestLastTick_ReadsBackTheLatestTickOfEachStationAndRepo(t *testing.T) {
	// Given sweep ticked on acme/widgets at 10:00 and then 11:00, and tidy at 12:00
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	paris := time.FixedZone("Paris", 3600)
	for _, tick := range []struct {
		station string
		at      time.Time
	}{{"sweep", admitted}, {"sweep", admitted.Add(time.Hour).In(paris)}, {"tidy", admitted.Add(2 * time.Hour)}} {
		if err := s.SetLastTick(t.Context(), "g", tick.station, "acme/widgets", tick.at); err != nil {
			t.Fatalf("set last tick: %v", err)
		}
	}

	// When reading sweep's last tick on the repo spelled in another case
	got, ok, err := s.LastTick(t.Context(), "g", "sweep", "Acme/Widgets")
	if err != nil {
		t.Fatalf("last tick: %v", err)
	}

	// Then it is 11:00 UTC
	if !ok || !got.Equal(admitted.Add(time.Hour)) || got.Location() != time.UTC {
		t.Errorf("last tick = %v, %t; want %v, true", got, ok, admitted.Add(time.Hour))
	}
}

func TestLastTick_AnswersFalseForAStationThatNeverTicked(t *testing.T) {
	// Given sweep ticked on acme/widgets
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if err := s.SetLastTick(t.Context(), "g", "sweep", "acme/widgets", admitted); err != nil {
		t.Fatalf("set last tick: %v", err)
	}

	// When reading sweep's last tick on acme/gadgets
	_, ok, err := s.LastTick(t.Context(), "g", "sweep", "acme/gadgets")
	if err != nil {
		t.Fatalf("last tick: %v", err)
	}

	// Then it never ticked
	if ok {
		t.Error("ok = true, want false")
	}
}

func TestScheduledMigration_KeepsEveryWorkItemRowAndColumnAndWhatReferencesIt(t *testing.T) {
	// Given a database at migration 0020 holding G-1 for acme/widgets#7 with every later column set, a failed run and
	// an answered comment
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 20))
	if err != nil {
		t.Fatalf("open at 0020: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	runID := failedRun(t, s)
	if _, err := s.writer.ExecContext(t.Context(), `UPDATE work_items SET branch_made = 1, pr_number = 12,
		pr_url = 'https://github.com/acme/widgets/pull/12', wait_for = 'pr_merged', wait_next = 'end',
		wait_outcome = 'merged', wait_run_id = ?`, runID); err != nil {
		t.Fatalf("set columns: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(),
		"INSERT INTO answered_comments (work_item_id, comment_id) VALUES ((SELECT id FROM work_items), 'c1')"); err != nil {
		t.Fatalf("answer comment: %v", err)
	}
	const columns = `SELECT id, factory, letter, number, repo, issue_number, title, body, author, issue_created_at,
		station, created_at, seq, branch_made, pr_number, pr_url, wait_for, wait_next, wait_outcome, wait_run_id
		FROM work_items`
	before := readWorkItemRows(t, s, columns)
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with the migrations up to 0021, then with every migration
	s, _, err = open(t.Context(), path, migrationsUpTo(t, 21))
	if err != nil {
		t.Fatalf("open at 0021: %v", err)
	}
	at0021 := readWorkItemRows(t, s, columns)
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	s, _ = openFS(t, path, migrationFiles)

	// Then the row is unchanged by 0021, not scheduled, its run and answered comment still reference it, and the repo
	// and issue stay unique
	if diff := cmp.Diff(before, at0021); diff != "" {
		t.Errorf("work items (-before +after):\n%s", diff)
	}
	items, err := s.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].ScheduledBy != "" {
		t.Errorf("work items = %+v, want one not scheduled", items)
	}
	if d := detail(t, s); d.Run == nil || d.Run.ID != runID {
		t.Errorf("run = %+v, want run %d", d.Run, runID)
	}
	var violations int
	if err := s.reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(
		&violations); err != nil {
		t.Fatalf("foreign key check: %v", err)
	}
	if violations != 0 {
		t.Errorf("foreign key violations = %d, want 0", violations)
	}
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err == nil {
		t.Error("inserting acme/widgets#7 again succeeded, want an error")
	}
}

func readWorkItemRows(t *testing.T, s *Store, query string) [][]any {
	t.Helper()
	rows, err := s.reader.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("read work items: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var got [][]any
	for rows.Next() {
		values := make([]any, 20)
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatalf("scan work item: %v", err)
		}
		got = append(got, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read work items: %v", err)
	}
	return got
}

func TestWorkItem_ReadsBackTheOriginStationOrNoneWhenNoAgentFiledIt(t *testing.T) {
	// Given G-1 filed by gizmo's triage station and G-2 with no origin
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	filed := newWorkItem("g", "acme/widgets", 1, admitted)
	filed.Origin = &workitem.Origin{Factory: "gizmo", Station: "triage"}
	if _, err := s.InsertWorkItem(t.Context(), filed); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 2, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When reading both back
	first, err := s.WorkItem(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	second, err := s.WorkItem(t.Context(), "G", 2)
	if err != nil {
		t.Fatalf("read G-2: %v", err)
	}

	// Then G-1 names its origin station and G-2 has none
	if diff := cmp.Diff(&workitem.Origin{Factory: "gizmo", Station: "triage"}, first.Origin); diff != "" {
		t.Errorf("G-1 origin (-want +got):\n%s", diff)
	}
	if second.Origin != nil {
		t.Errorf("G-2 origin = %+v, want none", second.Origin)
	}
}

func TestWorkItem_ReadsBackItsStartStation(t *testing.T) {
	// Given G-1 admitted at gizmo's build station
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	started := newWorkItem("g", "acme/widgets", 1, admitted)
	started.StartStation = "build"
	if _, err := s.InsertWorkItem(t.Context(), started); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When reading it back
	got, err := s.WorkItem(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}

	// Then it names build as its start station
	if got.StartStation != "build" {
		t.Errorf("start station = %q, want build", got.StartStation)
	}
}

func TestStartStationMigration_LeavesAnEarlierWorkItemWithNoStartStation(t *testing.T) {
	// Given a database at migration 0023 holding G-1
	path := filepath.Join(t.TempDir(), "schematicx.db")
	s, _, err := open(t.Context(), path, migrationsUpTo(t, 23))
	if err != nil {
		t.Fatalf("open at 0023: %v", err)
	}
	insertWorkItemAtSchema(t, s)
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration and reading G-1 back
	s, _ = openFS(t, path, migrationFiles)
	got, err := s.WorkItem(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}

	// Then it has no start station
	if got.StartStation != "" {
		t.Errorf("start station = %q, want none", got.StartStation)
	}
}

func TestEndWorkItem_MarksItsTicketDone(t *testing.T) {
	// Given G-1 for acme/widgets#7, its ticket in progress
	s, _ := openFS(t, filepath.Join(t.TempDir(), "schematicx.db"), migrationFiles)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// When ending G-1
	if _, _, _, err := s.EndWorkItem(t.Context(), "G", 1, newEntry(t, run.KindDone),
		run.Finish{Summary: "Ended.", Next: run.End}, admitted, nil); err != nil {
		t.Fatalf("end G-1: %v", err)
	}

	// Then its ticket is done
	w, err := s.WorkItem(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if w.Ticket == nil || w.Ticket.State != ticket.Done {
		t.Errorf("ticket = %+v, want one that is done", w.Ticket)
	}
}
