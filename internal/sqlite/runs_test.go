package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func openRunStore(t *testing.T) *Store {
	t.Helper()
	s := openMigrated(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 7, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	return s
}

func newEntry(t *testing.T, kind string) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(kind, factory.MessageData{Text: kind}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEndRun_RefusesARunAlreadyEndedAndLeavesTheSeq(t *testing.T) {
	// Given G-1 with a run of two entries that ended done, so seq 3
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.AddRunEntry(t.Context(), runID, newEntry(t, factory.KindMessage)); err != nil {
		t.Fatalf("add entry: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunDone, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When ending it again as failed
	_, err = s.EndRun(t.Context(), runID, factory.RunFailed, "late", admitted)

	// Then it answers ErrNotFound and the run stays done at seq 3
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("second EndRun = %v, want ErrNotFound", err)
	}
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if d.Seq != 3 || d.Run.Status != factory.RunDone {
		t.Errorf("seq %d, status %s; want 3, done", d.Seq, d.Run.Status)
	}
}

func TestListWaitingWorkItems_LeavesOutAWorkItemWithARun(t *testing.T) {
	// Given G-1 with a run and G-2 without
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
	if _, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue)); err != nil {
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
	runID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	return runID
}

func TestQueueRun_ListsTheWorkItemAsWaitingAndStartRunStartsTheQueuedRun(t *testing.T) {
	// Given G-1 whose run failed, at seq 2
	s := openRunStore(t)
	firstID := failedRun(t, s)

	// When queuing a run after the failed one, listing the waiting work items and starting a run
	seq, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted)
	if err != nil {
		t.Fatalf("queue run: %v", err)
	}
	items, err := s.ListWaitingWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	queued := detail(t, s)
	secondID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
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
	if queued.Run == nil || queued.Run.Status != factory.RunQueued || len(queued.Entries) != 0 {
		t.Errorf("queued detail = %+v, want a queued run without entries", queued)
	}
	if secondID == firstID || secondID != queued.Run.ID {
		t.Errorf("started run %d, want the queued run %d, not the failed run %d", secondID, queued.Run.ID, firstID)
	}
	if d := detail(t, s); d.Run.Status != factory.RunRunning || len(d.Entries) != 1 {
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
	runID, _, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunDone, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When queuing a run after a failed one for each
	_, errDone := s.QueueRun(t.Context(), "G", 1, factory.RunFailed, admitted)
	_, errNone := s.QueueRun(t.Context(), "G", 2, factory.RunFailed, admitted)

	// Then both answer ErrStatusDiffers and G-1 keeps its done run at seq 2
	if !errors.Is(errDone, factory.ErrStatusDiffers) || !errors.Is(errNone, factory.ErrStatusDiffers) {
		t.Errorf("QueueRun = %v, %v; want ErrStatusDiffers for both", errDone, errNone)
	}
	if d := detail(t, s); d.Run.Status != factory.RunDone || d.Seq != 2 {
		t.Errorf("G-1 status %s at seq %d, want done at 2", d.Run.Status, d.Seq)
	}
}

func TestQueueRun_AnswersErrNotFoundForAnUnknownWorkItem(t *testing.T) {
	// Given a store with only G-1
	s := openRunStore(t)

	// When queuing a run of G-9
	_, err := s.QueueRun(t.Context(), "G", 9, factory.RunFailed, admitted)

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
	runID, started, err := s.StartRun(t.Context(), "G", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	added, err := s.AddRunEntry(t.Context(), runID, newEntry(t, factory.KindMessage))
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	ended, err := s.EndRun(t.Context(), runID, factory.RunDone, "", admitted)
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

func TestEndRunWithEntry_StoresTheEntryAndTheEndAtTheNextTwoSeq(t *testing.T) {
	// Given G-1 with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When ending it failed with a failed entry
	entrySeq, endSeq, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, factory.KindFailed), factory.RunFailed, "boom",
		factory.Finish{}, admitted)
	if err != nil {
		t.Fatalf("EndRunWithEntry: %v", err)
	}

	// Then the entry is stored at seq 2, the run ended failed at seq 3
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	last := d.Entries[len(d.Entries)-1]
	if entrySeq != 2 || endSeq != 3 || last.Kind != factory.KindFailed || last.Seq != 2 || d.Seq != 3 ||
		d.Run.Status != factory.RunFailed || d.Run.FailureReason != "boom" {
		t.Errorf("seqs %d, %d; last entry %s at %d; seq %d, run %+v; want 2, 3, failed at 2, 3, failed boom",
			entrySeq, endSeq, last.Kind, last.Seq, d.Seq, d.Run)
	}
}

func TestEndRunWithEntry_StoresWhatTheAgentHandedInThroughFinishOnADoneRun(t *testing.T) {
	// Given G-1 with a running run
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When ending it done with what the agent handed in through finish
	finish := factory.Finish{Summary: "Labelled it.\nNext: **Review**", Short: "labelled it", Next: "review"}
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, factory.KindDone), factory.RunDone, "", finish,
		admitted); err != nil {
		t.Fatalf("EndRunWithEntry: %v", err)
	}

	// Then the run holds the summary, the short phrase and the station its exit leads to
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	if diff := cmp.Diff(finish, d.Run.Finish); d.Run.Status != factory.RunDone || diff != "" {
		t.Errorf("run %+v; finish (-want +got):\n%s", d.Run, diff)
	}
}

func TestEndRunWithEntry_StoresNoEntryWhenTheRunAlreadyEnded(t *testing.T) {
	// Given G-1 with a run that ended done, so seq 2
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunDone, "", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When ending it again with a failed entry
	_, _, err = s.EndRunWithEntry(t.Context(), runID, newEntry(t, factory.KindFailed), factory.RunFailed, "late",
		factory.Finish{}, admitted)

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

// finishAndMove ends G-1's running run done through finish to next and starts the run queued by the move, if any.
func finishAndMove(t *testing.T, s *Store, runID int64, next string) (newRunID int64, moved *factory.Move) {
	t.Helper()
	_, _, moved, err := s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone), factory.Finish{Next: next},
		factory.Arrival{Station: next}, admitted)
	if err != nil {
		t.Fatalf("FinishRunAndMove to %s: %v", next, err)
	}
	if moved == nil {
		return 0, nil
	}
	newRunID, _, err = s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run at %s: %v", next, err)
	}
	return newRunID, moved
}

func readG1(t *testing.T, s *Store) WorkItemDetail {
	t.Helper()
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("read G-1: %v", err)
	}
	return d
}

func TestStartRun_StoresTheFirstRunAtTheWorkItemsStationAsAgentNumberOne(t *testing.T) {
	// Given G-1 at station implement without a run
	s := openRunStore(t)

	// When starting its first run
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// Then the run is at implement with number 1
	d := readG1(t, s)
	if d.Run.Station != "implement" || d.Run.Number != 1 {
		t.Errorf("run at %q number %d, want implement number 1", d.Run.Station, d.Run.Number)
	}
}

func TestStartRun_RefusesAWorkItemThatHasEndedAndStoresNoRun(t *testing.T) {
	// Given G-1 ended without an agent, which leaves it one done run
	s := openRunStore(t)
	if _, _, _, err := s.EndWorkItem(t.Context(), "g", 1, newEntry(t, factory.KindDone), factory.Finish{}, admitted,
		nil); err != nil {
		t.Fatalf("end G-1: %v", err)
	}

	// When starting a run of G-1
	_, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))

	// Then it answers ErrWorkItemEnded and G-1 still has only its done run
	if !errors.Is(err, factory.ErrWorkItemEnded) {
		t.Errorf("start run = %v, want ErrWorkItemEnded", err)
	}
	runs, err := s.Runs(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("runs of G-1: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != factory.RunDone {
		t.Errorf("runs = %+v, want only the done run", runs)
	}
}

func TestFinishRunAndMove_EndsTheRunDoneAndQueuesAnAgentAtTheNextStation(t *testing.T) {
	// Given G-1 at implement with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it finishes with the outcome approve leading to review
	finish := factory.Finish{Summary: "Done.\nNext: **Review**", Short: "done", Outcome: "approve", Next: "review"}
	entrySeq, endSeq, moved, err := s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone), finish,
		factory.Arrival{Station: finish.Next}, admitted)
	if err != nil {
		t.Fatalf("FinishRunAndMove: %v", err)
	}

	// Then the run is done holding the finish, the done entry is at seq 2, the move at seq 4, G-1 is at review and
	// its latest run is queued there as agent 1
	runs, err := s.Runs(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if diff := cmp.Diff(finish, runs[0].Finish); runs[0].Status != factory.RunDone || diff != "" {
		t.Errorf("first run %+v; finish (-want +got):\n%s", runs[0], diff)
	}
	d := readG1(t, s)
	if entrySeq != 2 || endSeq != 4 || d.Seq != 4 {
		t.Errorf("seqs %d, %d, item seq %d; want 2, 4, 4", entrySeq, endSeq, d.Seq)
	}
	if diff := cmp.Diff(&factory.Move{Station: "review", Number: 1}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	if d.Item.Station != "review" || d.Run.Status != factory.RunQueued || d.Run.Station != "review" || d.Run.Number != 1 {
		t.Errorf("item at %q, latest run %+v; want review with a queued run at review number 1", d.Item.Station, d.Run)
	}
}

func TestFinishRunAndMove_NumbersARevisitOneAboveTheStationsEarlierRuns(t *testing.T) {
	// Given G-1 that went from implement to review, whose review run is going
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	reviewRun, _ := finishAndMove(t, s, runID, "review")

	// When the review run finishes with changes leading back to implement
	_, moved := finishAndMove(t, s, reviewRun, "implement")

	// Then an agent numbered 2 runs at implement
	d := readG1(t, s)
	if diff := cmp.Diff(&factory.Move{Station: "implement", Number: 2}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	if d.Item.Station != "implement" || d.Run.Station != "implement" || d.Run.Number != 2 {
		t.Errorf("item at %q, latest run %+v; want implement number 2", d.Item.Station, d.Run)
	}
}

func TestFinishRunAndMove_AtEndQueuesNoRunAndLeavesTheWorkItemDone(t *testing.T) {
	// Given G-1 at implement with a running run
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it finishes with the exit end
	_, moved := finishAndMove(t, s, runID, factory.End)

	// Then nothing moved: G-1 stays at implement and its latest run is the done one
	d := readG1(t, s)
	if moved != nil || d.Item.Station != "implement" || d.Run.ID != runID || d.Run.Status != factory.RunDone {
		t.Errorf("move %+v, item at %q, latest run %+v; want no move, implement, run %d done", moved, d.Item.Station,
			d.Run, runID)
	}
}

func TestFinishRunAndMove_MovesNothingWhenTheRunAlreadyEnded(t *testing.T) {
	// Given G-1 at implement whose run ended failed, at the time limit, before its finish was stored
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunFailed, "stopped at the time limit", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	before := readG1(t, s)

	// When storing the finish leading to review
	_, _, _, err = s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone), factory.Finish{Next: "review"},
		factory.Arrival{Station: "review"}, admitted)

	// Then it answers ErrNotFound, G-1 stays at implement and no run is queued
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("FinishRunAndMove = %v, want ErrNotFound", err)
	}
	d := readG1(t, s)
	if d.Item.Station != "implement" || d.Run.ID != runID || d.Run.Status != factory.RunFailed || d.Seq != before.Seq {
		t.Errorf("item at %q, latest run %+v, seq %d; want implement, run %d failed, seq %d", d.Item.Station, d.Run,
			d.Seq, runID, before.Seq)
	}
}

func TestQueueRun_QueuesTheSameAgentAsTheFailedRun(t *testing.T) {
	// Given G-1 whose second visit to implement failed
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	reviewRun, _ := finishAndMove(t, s, runID, "review")
	implementRun, _ := finishAndMove(t, s, reviewRun, "implement")
	if _, err := s.EndRun(t.Context(), implementRun, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When queueing a retry
	if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// Then the queued run is agent 2 at implement again
	d := readG1(t, s)
	if d.Run.Status != factory.RunQueued || d.Run.Station != "implement" || d.Run.Number != 2 {
		t.Errorf("latest run %+v, want queued at implement number 2", d.Run)
	}
}

func TestQueueRun_CarriesNoSessionIntoAClaudeRetry(t *testing.T) {
	// Given G-1 whose claude run in session S failed
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetRunSession(t.Context(), runID, "S"); err != nil {
		t.Fatalf("set session: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When queueing a retry
	if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// Then the queued run starts fresh
	resume, err := s.QueuedResume(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("QueuedResume: %v", err)
	}
	if resume != (factory.QueuedResume{}) {
		t.Errorf("queued resume = %+v, want a fresh start", resume)
	}
}

func TestQueueRun_CarriesTheFailedCodexRunsThreadIntoItsRetry(t *testing.T) {
	// Given G-1 whose codex run in thread T failed
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetRunProvider(t.Context(), runID, "codex", ""); err != nil {
		t.Fatalf("set provider: %v", err)
	}
	if err := s.SetRunSession(t.Context(), runID, "T"); err != nil {
		t.Fatalf("set session: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runID, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}

	// When queueing a retry
	if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// Then the queued run resumes thread T with no prompt of its own
	resume, err := s.QueuedResume(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("QueuedResume: %v", err)
	}
	if want := (factory.QueuedResume{Session: "T"}); resume != want {
		t.Errorf("queued resume = %+v, want %+v", resume, want)
	}
}

func TestEarlierAgents_ListsTheOtherAgentsInStartOrderWithTheirLatestRunsFinishAndProvider(t *testing.T) {
	// Given G-1 that went implement on claude → review on codex → implement again, whose second implement agent
	// failed once and was queued again
	s := openRunStore(t)
	implementRun, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	built := factory.Finish{Summary: "Built it.\nNext: **Review**", Short: "built it", Next: "review"}
	if _, _, _, err := s.FinishRunAndMove(t.Context(), implementRun, newEntry(t, factory.KindDone), built,
		factory.Arrival{Station: built.Next}, admitted); err != nil {
		t.Fatalf("finish implement: %v", err)
	}
	reviewRun, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start review: %v", err)
	}
	if err := s.SetRunProvider(t.Context(), reviewRun, "codex", "gpt-5"); err != nil {
		t.Fatalf("set review provider: %v", err)
	}
	reviewed := factory.Finish{
		Summary: "Needs tests.\nNext: **Implement**", Short: "needs tests", Outcome: "changes", Next: "implement",
	}
	if _, _, _, err := s.FinishRunAndMove(t.Context(), reviewRun, newEntry(t, factory.KindDone), reviewed,
		factory.Arrival{Station: reviewed.Next}, admitted.Add(time.Minute)); err != nil {
		t.Fatalf("finish review: %v", err)
	}
	againRun, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start implement again: %v", err)
	}
	if _, err := s.EndRun(t.Context(), againRun, factory.RunFailed, "boom", admitted); err != nil {
		t.Fatalf("end run: %v", err)
	}
	if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// When listing G-1's earlier agents
	agents, err := s.EarlierAgents(t.Context(), "g", 1)
	if err != nil {
		t.Fatalf("EarlierAgents: %v", err)
	}

	// Then they are implement 1 on claude and review 1 on codex, each done with its finish, and not the agent being
	// retried
	want := []factory.Agent{
		{
			RunID: implementRun, Station: "implement", Number: 1, Status: factory.RunDone, EndedAt: admitted, Finish: built,
			Provider: "claude",
		},
		{
			RunID: reviewRun, Station: "review", Number: 1, Status: factory.RunDone, EndedAt: admitted.Add(time.Minute), Finish: reviewed,
			Provider: "codex",
		},
	}
	if diff := cmp.Diff(want, agents); diff != "" {
		t.Errorf("earlier agents (-want +got):\n%s", diff)
	}
}

func TestEarlierAgents_ListsNoneForAWorkItemAtItsFirstAgent(t *testing.T) {
	// Given G-1 with its first run going
	s := openRunStore(t)
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When listing G-1's earlier agents
	agents, err := s.EarlierAgents(t.Context(), "g", 1)

	// Then there are none
	if err != nil || len(agents) != 0 {
		t.Errorf("EarlierAgents = %+v, %v; want none", agents, err)
	}
}

// buildReviewBuild takes G-1 implement → review (outcome changes) → implement, and returns the three runs' ids; the
// second implement run is running.
func buildReviewBuild(t *testing.T, s *Store) (first, review, second int64) {
	t.Helper()
	first, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	built := factory.Finish{Summary: "Built it.\nNext: **Review**", Short: "built it", Next: "review"}
	if _, _, _, err := s.FinishRunAndMove(t.Context(), first, newEntry(t, factory.KindDone), built,
		factory.Arrival{Station: built.Next}, admitted.Add(time.Minute)); err != nil {
		t.Fatalf("finish implement: %v", err)
	}
	review, _, err = s.StartRun(t.Context(), "g", 1, admitted.Add(2*time.Minute), newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start review: %v", err)
	}
	reviewed := factory.Finish{
		Summary: "Needs tests.\nNext: **Implement**", Short: "needs tests", Outcome: "changes", Next: "implement",
	}
	if _, _, _, err := s.FinishRunAndMove(t.Context(), review, newEntry(t, factory.KindDone), reviewed,
		factory.Arrival{Station: reviewed.Next}, admitted.Add(3*time.Minute)); err != nil {
		t.Fatalf("finish review: %v", err)
	}
	second, _, err = s.StartRun(t.Context(), "g", 1, admitted.Add(4*time.Minute), newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start implement again: %v", err)
	}
	return first, review, second
}

type agentSeen struct {
	Station string
	Number  int
	Status  factory.Status
	Outcome string
	Short   string
}

func agentsSeen(agents []factory.Run) []agentSeen {
	seen := make([]agentSeen, 0, len(agents))
	for _, a := range agents {
		seen = append(seen, agentSeen{a.Station, a.Number, a.Status, a.Finish.Outcome, a.Finish.Short})
	}
	return seen
}

func TestWorkItemDetail_ListsEachAgentOnceInStartOrderWithItsLatestRun(t *testing.T) {
	// Given G-1 that went implement → review → implement
	s := openRunStore(t)
	_, _, second := buildReviewBuild(t, s)

	// When reading G-1
	d := readG1(t, s)

	// Then its agents are implement 1 done, review 1 done with changes and implement 2 running
	want := []agentSeen{
		{"implement", 1, factory.RunDone, "", "built it"},
		{"review", 1, factory.RunDone, "changes", "needs tests"},
		{"implement", 2, factory.RunRunning, "", ""},
	}
	if diff := cmp.Diff(want, agentsSeen(d.Agents)); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
	if d.Agents[2].ID != second {
		t.Errorf("last agent's run = %d, want %d", d.Agents[2].ID, second)
	}
}

func TestWorkItemDetail_ListsARetriedAgentOnceWithItsLatestRunsStatus(t *testing.T) {
	// Given G-1 whose first agent failed and was queued again
	s := openRunStore(t)
	runID := failedRun(t, s)
	if _, err := s.QueueRun(t.Context(), "g", 1, factory.RunFailed, admitted); err != nil {
		t.Fatalf("QueueRun: %v", err)
	}

	// When reading G-1
	d := readG1(t, s)

	// Then it has one agent, implement 1, at its queued run
	want := []agentSeen{{"implement", 1, factory.RunQueued, "", ""}}
	if diff := cmp.Diff(want, agentsSeen(d.Agents)); diff != "" {
		t.Errorf("agents (-want +got):\n%s", diff)
	}
	if d.Agents[0].ID == runID {
		t.Errorf("agent's run = %d, the failed one; want the queued one", runID)
	}
}

func TestAgentRun_AnswersTheAgentsLatestRunWithItsEntries(t *testing.T) {
	// Given G-1 that went implement → review → implement
	s := openRunStore(t)
	first, _, _ := buildReviewBuild(t, s)

	// When reading agent implement 1 of g-1
	got, err := s.AgentRun(t.Context(), "g", 1, "implement", 1)
	// Then it is the first run, done at its end, with its issue and done entries
	if err != nil {
		t.Fatalf("AgentRun: %v", err)
	}
	if got.Run.ID != first || got.Run.Status != factory.RunDone || !got.Run.EndedAt.Equal(admitted.Add(time.Minute)) {
		t.Errorf("run %+v, want run %d done at %v", got.Run, first, admitted.Add(time.Minute))
	}
	kinds := make([]string, 0, len(got.Entries))
	for _, e := range got.Entries {
		kinds = append(kinds, e.Kind)
	}
	if diff := cmp.Diff([]string{factory.KindIssue, factory.KindDone}, kinds); diff != "" {
		t.Errorf("entry kinds (-want +got):\n%s", diff)
	}
}

func TestAgentRun_AnswersErrNotFoundForAnUnknownWorkItemOrAgent(t *testing.T) {
	// Given G-1 that went implement → review → implement
	s := openRunStore(t)
	buildReviewBuild(t, s)

	for _, tc := range []struct {
		name, letter, station string
		number, agent         int
	}{
		{"unknown work item", "g", "implement", 2, 1},
		{"unknown station", "g", "nope", 1, 1},
		{"unknown number", "g", "implement", 1, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When reading the agent
			_, err := s.AgentRun(t.Context(), tc.letter, tc.number, tc.station, tc.agent)

			// Then it answers ErrNotFound
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("AgentRun = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestStartRun_StoresEveryEntryInOrderAndReturnsTheSeqAfterTheLast(t *testing.T) {
	// Given G-1 without a run
	s := openRunStore(t)

	// When starting its run with an issue and a handoff entry
	_, seq, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue), newEntry(t, factory.KindHandoff))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// Then the run holds the issue at seq 1 and the handoff at seq 2, which StartRun returned
	d := readG1(t, s)
	type stored struct {
		Kind string
		Seq  int64
	}
	var got []stored
	for _, e := range d.Entries {
		got = append(got, stored{Kind: e.Kind, Seq: e.Seq})
	}
	want := []stored{{Kind: factory.KindIssue, Seq: 1}, {Kind: factory.KindHandoff, Seq: 2}}
	if diff := cmp.Diff(want, got); seq != 2 || diff != "" {
		t.Errorf("returned seq %d, want 2; entries (-want +got):\n%s", seq, diff)
	}
}

func TestPullRequest_AnswersThePRSetForTheRunsWorkItem(t *testing.T) {
	// Given G-1 with a run whose work item has had PR #12 set
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When reading the run's PR
	number, url, err := s.PullRequest(t.Context(), runID)

	// Then it is PR #12 with its URL
	if err != nil || number != 12 || url != "https://github.com/acme/widgets/pull/12" {
		t.Errorf("PullRequest = %d, %q, %v; want 12 and its URL", number, url, err)
	}
}

func TestPullRequest_AnswersNoneForAWorkItemWithoutAPR(t *testing.T) {
	// Given G-1 with a run and no PR
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When reading the run's PR
	number, url, err := s.PullRequest(t.Context(), runID)

	// Then it is number 0 and no URL
	if err != nil || number != 0 || url != "" {
		t.Errorf("PullRequest = %d, %q, %v; want 0, \"\", nil", number, url, err)
	}
}

func TestWorkItemDetail_CarriesTheWorkItemsPR(t *testing.T) {
	// Given G-1 with a run whose work item has had PR #12 set
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When reading G-1's detail
	d := detail(t, s)

	// Then it holds PR #12 with its URL
	want := &PullRequest{Number: 12, URL: "https://github.com/acme/widgets/pull/12"}
	if diff := cmp.Diff(want, d.PR); diff != "" {
		t.Errorf("PR (-want +got):\n%s", diff)
	}
}

func TestWorkItemDetail_HasNoPRWhenNoneIsSet(t *testing.T) {
	// Given G-1 with a run and no PR
	s := openRunStore(t)
	if _, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue)); err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When reading G-1's detail
	d := detail(t, s)

	// Then it has no PR
	if d.PR != nil {
		t.Errorf("PR = %+v, want nil", d.PR)
	}
}

func questionEntry(t *testing.T, text string) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(factory.KindQuestion, factory.QuestionData{Text: text, At: formatTime(admitted)}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestParkRun_MovesTheRunToWaitingWithItsQuestionAndEntryAtTheNextTwoSeq(t *testing.T) {
	// Given G-1 with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When parking it with a question
	entrySeq, waitSeq, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?")
	if err != nil {
		t.Fatalf("ParkRun: %v", err)
	}

	// Then the question entry is at seq 2 and the run waits at seq 3 holding the question, without an end
	d := readG1(t, s)
	last := d.Entries[len(d.Entries)-1]
	if entrySeq != 2 || waitSeq != 3 || d.Seq != 3 || last.Kind != factory.KindQuestion || last.Seq != 2 {
		t.Errorf("seqs %d, %d; work item seq %d; last entry %s at %d; want 2, 3, 3, question at 2",
			entrySeq, waitSeq, d.Seq, last.Kind, last.Seq)
	}
	if d.Run.Status != factory.RunWaiting || d.Run.Question != "Which colour?" || !d.Run.EndedAt.IsZero() {
		t.Errorf("run = %+v, want waiting with the question and no end", d.Run)
	}
}

func TestParkRun_RefusesARunThatIsNotRunningAndChangesNothing(t *testing.T) {
	// Given G-1 with a run that ended failed, so seq 2
	s := openRunStore(t)
	runID := failedRun(t, s)

	// When parking it
	_, _, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?")

	// Then it answers ErrNotFound and the run stays failed with no question, its one entry and seq 2
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ParkRun = %v, want ErrNotFound", err)
	}
	d := readG1(t, s)
	if d.Run.Status != factory.RunFailed || d.Run.Question != "" || len(d.Entries) != 1 || d.Seq != 2 {
		t.Errorf("run %+v with %d entries at seq %d; want failed, no question, 1 entry at seq 2", d.Run,
			len(d.Entries), d.Seq)
	}
}

func TestSetRunSession_KeepsTheFirstSessionOfTheRun(t *testing.T) {
	// Given G-1 with a running run whose session is set
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetRunSession(t.Context(), runID, "session-1"); err != nil {
		t.Fatalf("SetRunSession: %v", err)
	}

	// When setting another session
	if err := s.SetRunSession(t.Context(), runID, "session-2"); err != nil {
		t.Fatalf("second SetRunSession: %v", err)
	}

	// Then the run keeps the first
	if got := readG1(t, s).Run.SessionID; got != "session-1" {
		t.Errorf("session = %q, want session-1", got)
	}
}

func TestRunResume_ReturnsWhatTheRunsTurnsStored(t *testing.T) {
	// Given a running run whose deadline, reminder, fallback, MCP token hash, grant branch and tokens were stored
	s := openRunStore(t)
	runID := runningRun(t, s)
	deadline := admitted.Add(time.Hour + 1500*time.Millisecond)
	if err := s.SetRunDeadline(t.Context(), runID, deadline); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunReminded(t.Context(), runID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunFallback(t.Context(), runID, "start afresh"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunMCPTokenHash(t.Context(), runID, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunGrantBranch(t.Context(), runID, "schematicx/G-1-label"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunTokens(t.Context(), runID, factory.Usage{InputTokens: 3, OutputTokens: 4}); err != nil {
		t.Fatal(err)
	}

	// When what the run keeps to resume is read
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}

	// Then it holds each, the deadline to the millisecond
	want := factory.RunResume{
		Deadline: deadline, Reminded: true, Fallback: "start afresh", Branch: "schematicx/G-1-label", MCPTokenHash: "abc",
		Usage: factory.Usage{InputTokens: 3, OutputTokens: 4},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("resume (-want +got):\n%s", diff)
	}
}

func TestRunResume_HasNoDeadlineOnceItIsCleared(t *testing.T) {
	// Given a running run whose deadline was stored and then cleared, as while it waits for its clone
	s := openRunStore(t)
	runID := runningRun(t, s)
	if err := s.SetRunDeadline(t.Context(), runID, admitted.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunDeadline(t.Context(), runID, time.Time{}); err != nil {
		t.Fatal(err)
	}

	// When what the run keeps to resume is read
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}

	// Then it has no deadline
	if !got.Deadline.IsZero() {
		t.Errorf("deadline = %v, want none", got.Deadline)
	}
}

func TestRunResume_ReturnsTheStoredFinishBoxWithItsArrival(t *testing.T) {
	// Given a running run whose finish box was stored with a finish, its arrival past a skipped station, a refusal, a
	// failure and a sign-in hold
	s := openRunStore(t)
	runID := runningRun(t, s)
	skipped := newEntry(t, factory.KindEvent)
	box := factory.FinishBox{
		Finish: &factory.Finish{
			Summary: "Labelled it.\nNext: **Review**", Short: "labelled", Outcome: "pass", Next: "review",
			ReviewedHead: "abc123", HoldFor: "pr_merged",
		},
		Arrival: &factory.Arrival{
			Station: "review", Wait: factory.WaitStation{WaitFor: "ci", Next: "merge"}, Skipped: []factory.Entry{skipped},
		},
		Failure: "no valid outcome", Refusals: 2, SignIn: "linear", SignInResume: "Signed in; go on.",
	}
	if err := s.SetRunFinishBox(t.Context(), runID, box); err != nil {
		t.Fatalf("SetRunFinishBox: %v", err)
	}

	// When what the run keeps to resume is read
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}

	// Then its box is the stored one, and the run is not parked
	if diff := cmp.Diff(box, got.Box); diff != "" {
		t.Errorf("box (-want +got):\n%s", diff)
	}
	if got.Parked {
		t.Error("parked = true, want false")
	}
}

func TestSetRunFinishBox_RefusesARunThatIsNotRunning(t *testing.T) {
	// Given G-1's run parked with a question
	s := openRunStore(t)
	runID := waitingRun(t, s)

	// When a finish box is stored on it
	err := s.SetRunFinishBox(t.Context(), runID, factory.FinishBox{Refusals: 1})

	// Then it is refused as not found, and the run is read as parked with an empty box
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetRunFinishBox = %v, want ErrNotFound", err)
	}
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Parked || got.Box.Refusals != 0 {
		t.Errorf("resume = %+v, want parked with no refusals", got)
	}
}

func TestRuns_GiveARunningRunNoFinishBeforeItEnds(t *testing.T) {
	// Given a running run whose agent's finish was stored in its finish box
	s := openRunStore(t)
	runID := runningRun(t, s)
	finish := factory.Finish{Summary: "Labelled it.\nNext: **End**", Short: "labelled", Next: factory.End}
	if err := s.SetRunFinishBox(t.Context(), runID, factory.FinishBox{Finish: &finish}); err != nil {
		t.Fatal(err)
	}

	// When the work item's runs are read
	runs, err := s.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}

	// Then the running run has no finish, as it has not ended done
	if len(runs) != 1 || runs[0].Finish != (factory.Finish{}) {
		t.Errorf("runs = %+v, want one without a finish", runs)
	}
}

func TestRunResume_KeepsAFinishThatNamesNoNextStation(t *testing.T) {
	// Given a running spawned agent's run whose box holds its finish, which names no next station
	s := openRunStore(t)
	runID := runningRun(t, s)
	finish := factory.Finish{Summary: "Reads well.", Short: "approved", Outcome: "approved"}
	if err := s.SetRunFinishBox(t.Context(), runID, factory.FinishBox{Finish: &finish}); err != nil {
		t.Fatalf("SetRunFinishBox: %v", err)
	}

	// When what the run keeps to resume is read
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}

	// Then its box holds that finish
	if diff := cmp.Diff(&finish, got.Box.Finish); diff != "" {
		t.Errorf("finish (-want +got):\n%s", diff)
	}
}
