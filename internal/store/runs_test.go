package store

import (
	"errors"
	"path/filepath"
	"testing"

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

func TestListWorkItemsWithoutRun_LeavesOutAWorkItemWithARun(t *testing.T) {
	// Given G-1 with a run and G-2 without
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	if _, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, run.KindIssue)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When listing the work items without a run
	items, err := s.ListWorkItemsWithoutRun(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Then only G-2 is listed
	if len(items) != 1 || items[0].Ref() != "G-2" {
		t.Errorf("items = %+v, want only G-2", items)
	}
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
