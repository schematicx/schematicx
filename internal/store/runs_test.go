package store

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

func openRunStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	return s
}

func newEntry(t *testing.T, kind string) run.Entry {
	t.Helper()
	e, err := run.NewEntry(kind, run.MessageData{Text: kind}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEndRun_RefusesARunAlreadyEndedAndLeavesTheSeq(t *testing.T) {
	// Given G-1 with a run of two entries that ended done, so seq 3
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.AddRunEntry(t.Context(), runID, newEntry(t, run.KindMessage)); err != nil {
		t.Fatalf("add entry: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, run.Done, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When ending it again as failed
	_, err = s.EndRun(t.Context(), runID, run.Failed, "late", admitted)

	// Then it answers ErrNotFound and the run stays done at seq 3
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("second EndRun = %v, want ErrNotFound", err)
	}
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if d.Seq != 3 || d.Run.Status != run.Done {
		t.Errorf("seq %d, status %s; want 3, done", d.Seq, d.Run.Status)
	}
}

func TestListWaitingWorkItems_LeavesOutAWorkItemWithARun(t *testing.T) {
	// Given G-1 with a run and G-2 without
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	if _, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When listing the waiting work items
	items, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then only G-2 is listed
	if len(items) != 1 || items[0].Ref() != "G-2" {
		t.Errorf("items = %+v, want only G-2", items)
	}
}

// failedRun stores a run of G-1 that ended failed.
func failedRun(t *testing.T, s *Store) int64 {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, run.Failed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return runID
}

func TestQueueRun_ListsTheWorkItemAsWaitingAndStartRunStartsTheQueuedRun(t *testing.T) {
	// Given G-1 whose run failed, at seq 2
	s := openRunStore(t)
	firstID := failedRun(t, s)

	// When queuing a run after the failed one, listing the waiting work items and starting a run
	seq, err := s.QueueRun(t.Context(), "g", 1, run.Failed, admitted)
	if err != nil {
		t.Fatalf("queue run: %v", err)
	}
	items, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	queued := detail(t, s)
	secondID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// Then the seq grew to 3, G-1 waited with a queued run without entries, the started run is that one, running, and
	// the failed run keeps its entry
	if seq != 3 {
		t.Errorf("seq = %d, want 3", seq)
	}
	if len(items) != 1 || items[0].Ref() != "G-1" {
		t.Errorf("waiting items = %+v, want G-1", items)
	}
	if queued.Run == nil || queued.Run.Status != run.Queued || len(queued.Entries) != 0 {
		t.Errorf("queued detail = %+v, want a queued run without entries", queued)
	}
	if secondID == firstID || secondID != queued.Run.ID {
		t.Errorf("started run %d, want the queued run %d, not the failed run %d", secondID, queued.Run.ID, firstID)
	}
	if d := detail(t, s); d.Run.Status != run.Running || len(d.Entries) != 1 {
		t.Errorf("started detail = %+v, want a running run with its one entry", d)
	}
	if old, err := New(s.reader).ListRunEntries(t.Context(), firstID); err != nil || len(old) != 1 {
		t.Errorf("failed run's entries = %+v, %v; want its one entry", old, err)
	}
}

func TestQueueRun_RefusesWhenTheLatestRunHasAnotherStatus(t *testing.T) {
	// Given G-1 with a done run, and G-2 without a run
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	runID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, run.Done, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When queuing a run after a failed one for each
	_, errDone := s.QueueRun(t.Context(), "G", 1, run.Failed, admitted)
	_, errNone := s.QueueRun(t.Context(), "G", 2, run.Failed, admitted)

	// Then both answer ErrStatusDiffers and G-1 keeps its done run at seq 2
	if !errors.Is(errDone, run.ErrStatusDiffers) || !errors.Is(errNone, run.ErrStatusDiffers) {
		t.Errorf("QueueRun = %v, %v; want ErrStatusDiffers for both", errDone, errNone)
	}
	if d := detail(t, s); d.Run.Status != run.Done || d.Seq != 2 {
		t.Errorf("G-1 status %s at seq %d, want done at 2", d.Run.Status, d.Seq)
	}
}

func TestQueueRun_AnswersErrNotFoundForAnUnknownWorkItem(t *testing.T) {
	// Given a store with only G-1
	s := openRunStore(t)

	// When queuing a run of G-9
	_, err := s.QueueRun(t.Context(), "G", 9, run.Failed, admitted)

	// Then it answers ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("QueueRun = %v, want ErrNotFound", err)
	}
}

func detail(t *testing.T, s *Store) WorkItemDetail {
	t.Helper()
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	return d
}

func TestRunWrites_ReturnTheWorkItemsSeqAfterEachChange(t *testing.T) {
	// Given G-1 at seq 0 without a run
	s := openRunStore(t)

	// When starting a run, adding an entry and ending the run
	runID, started, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	added, err := s.AddRunEntry(t.Context(), runID, newEntry(t, run.KindMessage))
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	ended, err := s.EndRun(t.Context(), runID, run.Done, "", admitted)
	if err != nil {
		t.Fatalf("end run: %v", err)
	}

	// Then they return seq 1, 2 and 3, and the stored entries carry 1 and 2
	if started != 1 || added != 2 || ended != 3 {
		t.Errorf("seqs = %d, %d, %d; want 1, 2, 3", started, added, ended)
	}
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if len(d.Entries) != 2 || d.Entries[0].Seq != 1 || d.Entries[1].Seq != 2 {
		t.Errorf("entries = %+v, want seq 1 and 2", d.Entries)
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
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	runID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	// EndRun sets columns later migrations add, so the run is ended in SQL the 0005 schema has.
	_, err = s.writer.ExecContext(t.Context(),
		"UPDATE runs SET status = 'failed', failure_reason = 'boom', ended_at = ? WHERE id = ?", formatTime(admitted), runID)
	if err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, err := s.writer.ExecContext(t.Context(), "UPDATE work_items SET seq = seq + 1"); err != nil {
		t.Fatalf("bump seq: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// When opening it with every migration
	s, _ = openFS(t, path, migrationFiles)

	// Then G-1 still has that failed run with its entry and seq, and a run can be queued after it
	d := detail(t, s)
	if d.Run == nil || d.Run.ID != runID || d.Run.Status != run.Failed || len(d.Entries) != 1 || d.Seq != 2 {
		t.Errorf("detail = %+v, want failed run %d with one entry at seq 2", d, runID)
	}
	if _, err := s.QueueRun(t.Context(), "G", 1, run.Failed, admitted); err != nil {
		t.Errorf("queue run: %v", err)
	}
}

func TestEndRunWithEntry_StoresTheEntryAndTheEndAtTheNextTwoSeq(t *testing.T) {
	// Given G-1 with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When ending it failed with a failed entry
	entrySeq, endSeq, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, run.KindFailed), run.Failed, "boom",
		run.Finish{}, admitted)
	if err != nil {
		t.Fatalf("EndRunWithEntry: %v", err)
	}

	// Then the entry is stored at seq 2, the run ended failed at seq 3
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	last := d.Entries[len(d.Entries)-1]
	if entrySeq != 2 || endSeq != 3 || last.Kind != run.KindFailed || last.Seq != 2 || d.Seq != 3 ||
		d.Run.Status != run.Failed || d.Run.FailureReason != "boom" {
		t.Errorf("seqs %d, %d; last entry %s at %d; seq %d, run %+v; want 2, 3, failed at 2, 3, failed boom",
			entrySeq, endSeq, last.Kind, last.Seq, d.Seq, d.Run)
	}
}

func TestEndRunWithEntry_StoresWhatTheAgentHandedInThroughFinishOnADoneRun(t *testing.T) {
	// Given G-1 with a running run
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When ending it done with what the agent handed in through finish
	finish := run.Finish{Summary: "Labelled it.\nNext: **Review**", Short: "labelled it", Next: "review"}
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, run.KindDone), run.Done, "", finish,
		admitted); err != nil {
		t.Fatalf("EndRunWithEntry: %v", err)
	}

	// Then the run holds the summary, the short phrase and the station its exit leads to
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if diff := cmp.Diff(finish, d.Run.Finish); d.Run.Status != run.Done || diff != "" {
		t.Errorf("run %+v; finish (-want +got):\n%s", d.Run, diff)
	}
}

func TestEndRunWithEntry_StoresNoEntryWhenTheRunAlreadyEnded(t *testing.T) {
	// Given G-1 with a run that ended done, so seq 2
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, run.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, run.Done, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When ending it again with a failed entry
	_, _, err = s.EndRunWithEntry(t.Context(), runID, newEntry(t, run.KindFailed), run.Failed, "late",
		run.Finish{}, admitted)

	// Then it answers ErrNotFound and neither the entry nor a seq change is stored
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("EndRunWithEntry = %v, want ErrNotFound", err)
	}
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if len(d.Entries) != 1 || d.Seq != 2 {
		t.Errorf("%d entries at seq %d, want 1 at seq 2", len(d.Entries), d.Seq)
	}
}
