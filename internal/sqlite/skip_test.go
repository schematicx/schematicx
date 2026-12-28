package sqlite

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func skippedEntry(t *testing.T, station string) factory.Entry {
	t.Helper()
	data := factory.EventData{Event: factory.EventSkipped, At: formatTime(admitted), Station: station}
	e, err := factory.NewEntry(factory.KindEvent, data, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func entryLines(t *testing.T, s *Store, runID int64) []string {
	t.Helper()
	entries, err := s.RunEntries(t.Context(), runID)
	if err != nil {
		t.Fatalf("RunEntries: %v", err)
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, e.Kind+" "+string(e.Data))
	}
	return lines
}

func TestFinishRunAndMove_StoresTheSkippedEntriesAfterTheDoneEntryAndMovesPastThem(t *testing.T) {
	// Given G-1 at implement with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	issue, done, skipped := newEntry(t, factory.KindIssue), newEntry(t, factory.KindDone), skippedEntry(t, "review-altair")

	// When it finishes into review-altair, which is skipped on to review-polaris
	finish := factory.Finish{Short: "built", Next: "review-altair"}
	to := factory.Arrival{Station: "review-polaris", Skipped: []factory.Entry{skipped}}
	entrySeq, _, moved, err := s.FinishRunAndMove(t.Context(), runID, done, finish, to, admitted)
	if err != nil {
		t.Fatalf("FinishRunAndMove: %v", err)
	}

	// Then the run holds the done entry at seq 2 and the skipped entry after it, keeps the agent's exit, and G-1 is at
	// review-polaris with a queued run there
	want := []string{
		issue.Kind + " " + string(issue.Data), done.Kind + " " + string(done.Data),
		skipped.Kind + " " + string(skipped.Data),
	}
	if diff := cmp.Diff(want, entryLines(t, s, runID)); diff != "" {
		t.Errorf("entries (-want +got):\n%s", diff)
	}
	runs, err := s.Runs(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if entrySeq != 2 || runs[0].Finish.Next != "review-altair" {
		t.Errorf("done entry seq %d, stored exit %q; want 2, review-altair", entrySeq, runs[0].Finish.Next)
	}
	if diff := cmp.Diff(&factory.Move{Station: "review-polaris", Number: 1}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	d := readG1(t, s)
	if d.Item.Station != "review-polaris" || d.Run.Status != factory.RunQueued || d.Run.Station != "review-polaris" {
		t.Errorf("item at %q, latest run %+v; want review-polaris with a queued run there", d.Item.Station, d.Run)
	}
}

func TestFinishRunAndMove_KeepsNeitherTheDoneNorTheSkippedEntryWhenTheRunAlreadyEnded(t *testing.T) {
	// Given G-1 at implement whose run ended failed before its finish was stored
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunFailed, "stopped at the time limit", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	before := readG1(t, s)
	lines := entryLines(t, s, runID)

	// When storing a finish into review-altair skipped on to review-polaris
	to := factory.Arrival{Station: "review-polaris", Skipped: []factory.Entry{skippedEntry(t, "review-altair")}}
	_, _, _, err = s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone),
		factory.Finish{Next: "review-altair"}, to, admitted)

	// Then it answers ErrNotFound, the run's entries and G-1's seq are as before, and G-1 stays at implement
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("FinishRunAndMove = %v, want ErrNotFound", err)
	}
	if diff := cmp.Diff(lines, entryLines(t, s, runID)); diff != "" {
		t.Errorf("entries (-before +after):\n%s", diff)
	}
	if d := readG1(t, s); d.Item.Station != "implement" || d.Seq != before.Seq {
		t.Errorf("item at %q, seq %d; want implement, seq %d", d.Item.Station, d.Seq, before.Seq)
	}
}

func TestSettleWait_KeepsNeitherTheEventNorTheSkippedEntryWhenTheRunNoLongerHoldsTheWorkItem(t *testing.T) {
	// Given G-1 whose held run's wait was settled already
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted); err != nil {
		t.Fatalf("first SettleWait: %v", err)
	}
	before := readG1(t, s)
	lines := entryLines(t, s, runID)

	// When settling it again into review-altair, skipped on to review-polaris
	to := factory.Arrival{Station: "review-polaris", Skipped: []factory.Entry{skippedEntry(t, "review-altair")}}
	_, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), to, admitted)

	// Then it answers ErrNotFound, the run's entries and G-1's seq are as before, and G-1 stays at review
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SettleWait = %v, want ErrNotFound", err)
	}
	if diff := cmp.Diff(lines, entryLines(t, s, runID)); diff != "" {
		t.Errorf("entries (-before +after):\n%s", diff)
	}
	if d := readG1(t, s); d.Item.Station != "review" || d.Seq != before.Seq {
		t.Errorf("item at %q, seq %d; want review, seq %d", d.Item.Station, d.Seq, before.Seq)
	}
}
