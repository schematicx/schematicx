package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// toReview is the arrival at review, G-1's stored exit in heldG1, with no station skipped.
var toReview = factory.Arrival{Station: "review"}

// heldG1 is G-1 with PR #12, its run at implement finished through the outcome approve to review and held for
// pr_merged.
func heldG1(t *testing.T, s *Store) (runID int64, finish factory.Finish) {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	finish = factory.Finish{Summary: "Done.\nNext: **Review**", Short: "done", Outcome: "approve", Next: "review"}
	if _, _, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, factory.KindDone), finish, factory.WaitPRMerged,
		admitted); err != nil {
		t.Fatalf("FinishRunAndHold: %v", err)
	}
	return runID, finish
}

func eventEntry(t *testing.T) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(factory.KindEvent, factory.EventData{Event: factory.EventMerged, PR: 12, At: "2026-12-16T10:00:00Z"},
		admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestFinishRunAndHold_EndsTheRunDoneAndKeepsTheWorkItemAtItsStationWaiting(t *testing.T) {
	// Given G-1 at implement with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it finishes to review and is held for pr_merged
	finish := factory.Finish{Summary: "Done.\nNext: **Review**", Short: "done", Next: "review"}
	entrySeq, endSeq, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, factory.KindDone), finish,
		factory.WaitPRMerged, admitted)
	if err != nil {
		t.Fatalf("FinishRunAndHold: %v", err)
	}

	// Then the done entry is at seq 2, the end at 3, and G-1 stays at implement with its run done, waiting for pr_merged
	d := readG1(t, s)
	if entrySeq != 2 || endSeq != 3 || d.Seq != 3 {
		t.Errorf("seqs %d, %d, item seq %d; want 2, 3, 3", entrySeq, endSeq, d.Seq)
	}
	if d.Item.Station != "implement" || d.Run.ID != runID || d.Run.Status != factory.RunDone || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("item at %q waiting for %q, latest run %+v; want implement waiting for pr_merged with run %d done",
			d.Item.Station, d.WaitFor, d.Run, runID)
	}
}

func TestListGitHubWaits_ListsTheHeldWorkItemWithItsPRAndStoredExit(t *testing.T) {
	// Given G-1 with PR #12 held at implement after finishing through approve to review
	s := openRunStore(t)
	runID, _ := heldG1(t, s)

	// When listing the waits
	waits, err := s.ListGitHubWaits(t.Context())
	// Then G-1 is listed with its held run, PR, wait and exit
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 {
		t.Fatalf("waits = %+v, want one", waits)
	}
	w := waits[0]
	got := []any{
		w.RunID, w.Item.Ref(), w.Item.Repo, github.IssueNumber(w.Item.Ticket), w.Item.Station, w.PR, w.WaitFor, w.Next,
		w.Outcome,
	}
	want := []any{runID, "G-1", "acme/widgets", 7, "implement", 12, factory.WaitPRMerged, "review", "approve"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("wait (-want +got):\n%s", diff)
	}
}

func TestSettleWait_StoresTheEventThenMovesToTheStoredExitWithAQueuedRun(t *testing.T) {
	// Given G-1 held at implement for pr_merged, its exit review, at seq 3
	s := openRunStore(t)
	runID, _ := heldG1(t, s)

	// When settling the wait with a merged event
	eventSeq, endSeq, moved, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted)
	if err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// Then the event is the held run's entry at seq 4, the move ends at 5, G-1 is at review with a queued run there,
	// and nothing waits
	if eventSeq != 4 || endSeq != 5 {
		t.Errorf("seqs %d, %d; want 4, 5", eventSeq, endSeq)
	}
	if diff := cmp.Diff(&factory.Move{Station: "review", Number: 1}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	agent, err := s.AgentRun(t.Context(), "g", 1, "implement", 1)
	if err != nil {
		t.Fatal(err)
	}
	last := agent.Entries[len(agent.Entries)-1]
	if last.Kind != factory.KindEvent || last.Seq != 4 {
		t.Errorf("held run's last entry %s at %d, want event at 4", last.Kind, last.Seq)
	}
	d := readG1(t, s)
	if d.Item.Station != "review" || d.Run.Status != factory.RunQueued || d.WaitFor != "" {
		t.Errorf("item at %q waiting for %q, latest run %+v; want review, not waiting, queued run", d.Item.Station,
			d.WaitFor, d.Run)
	}
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil || len(waits) != 0 {
		t.Errorf("waits = %+v, %v; want none", waits, err)
	}
}

func TestSettleWait_AtEndMovesNothingAndLeavesTheWorkItemDone(t *testing.T) {
	// Given G-1 held at implement for pr_merged with its exit end
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, _, err := s.FinishRunAndHold(t.Context(), runID, newEntry(t, factory.KindDone), factory.Finish{Next: factory.End},
		factory.WaitPRMerged, admitted); err != nil {
		t.Fatalf("FinishRunAndHold: %v", err)
	}

	// When settling the wait
	eventSeq, endSeq, moved, err := s.SettleWait(t.Context(), runID, eventEntry(t), factory.Arrival{Station: factory.End}, admitted)
	if err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// Then no move is made, the seqs follow on, and G-1 stays at implement, done and not waiting
	d := readG1(t, s)
	if moved != nil || eventSeq != 4 || endSeq != 5 || d.Seq != 5 {
		t.Errorf("move %+v, seqs %d, %d, item seq %d; want nil, 4, 5, 5", moved, eventSeq, endSeq, d.Seq)
	}
	if d.Item.Station != "implement" || d.Run.Status != factory.RunDone || d.WaitFor != "" {
		t.Errorf("item at %q waiting for %q, latest run %+v; want implement, done, not waiting", d.Item.Station,
			d.WaitFor, d.Run)
	}
}

func TestSettleWait_RefusesAWaitAlreadySettledAndChangesNothing(t *testing.T) {
	// Given G-1 held for pr_merged and settled once
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted); err != nil {
		t.Fatalf("first SettleWait: %v", err)
	}
	before := readG1(t, s)

	// When settling it again
	_, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted)

	// Then the answer is ErrNotFound and the seq and runs are as they were
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	after := readG1(t, s)
	if after.Seq != before.Seq || len(after.Agents) != len(before.Agents) {
		t.Errorf("seq %d with %d agents, want %d with %d", after.Seq, len(after.Agents), before.Seq,
			len(before.Agents))
	}
}

func TestListWorkItemsWithRuns_CarriesTheWaitAndPROfAHeldWorkItem(t *testing.T) {
	// Given G-1 with PR #12 held for pr_merged
	s := openRunStore(t)
	heldG1(t, s)

	// When listing the work items with their runs
	items, err := s.ListWorkItemsWithRuns(t.Context())
	// Then G-1 carries the wait and PR #12
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].WaitFor != factory.WaitPRMerged || items[0].WaitPR != 12 {
		t.Errorf("items = %+v, want G-1 waiting for pr_merged on PR 12", items)
	}
}

func TestFinishRunAndMove_IntoAWaitStationQueuesNoRunAndHoldsTheWorkItemThere(t *testing.T) {
	// Given G-1 at implement with a running run holding its issue entry, so seq 1
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	// When it finishes to merge, a wait station for pr_merged that leads to deploy
	wait := factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: "deploy"}
	entrySeq, endSeq, moved, err := s.FinishRunAndMove(t.Context(), runID, newEntry(t, factory.KindDone),
		factory.Finish{Short: "built", Next: "merge"}, factory.Arrival{Station: "merge", Wait: wait}, admitted)
	if err != nil {
		t.Fatalf("FinishRunAndMove: %v", err)
	}

	// Then G-1 is at merge with no agent there, its latest run the done one, held by it for pr_merged with exit deploy,
	// the move numbered 0 at seq 4 and the hold at 5
	if diff := cmp.Diff(&factory.Move{Station: "merge"}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	if entrySeq != 2 || endSeq != 5 {
		t.Errorf("seqs %d, %d; want 2, 5", entrySeq, endSeq)
	}
	d := readG1(t, s)
	if d.Item.Station != "merge" || d.Run.ID != runID || d.Run.Status != factory.RunDone || len(d.Agents) != 1 {
		t.Errorf("item at %q, latest run %+v, %d agents; want merge, run %d done, one agent", d.Item.Station, d.Run,
			len(d.Agents), runID)
	}
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0].RunID != runID || waits[0].WaitFor != factory.WaitPRMerged ||
		waits[0].Next != "deploy" || waits[0].Item.Station != "merge" {
		t.Errorf("waits = %+v, want G-1 at merge held by run %d for pr_merged to deploy", waits, runID)
	}
}

func TestSettleWait_IntoAWaitStationHoldsTheWorkItemThereAgainWithoutARun(t *testing.T) {
	// Given G-1 held at implement for pr_merged, its exit review
	s := openRunStore(t)
	runID, _ := heldG1(t, s)

	// When settling the wait, with review a wait station for pr_merged that leads to end
	_, _, moved, err := s.SettleWait(t.Context(), runID, eventEntry(t),
		factory.Arrival{Station: "review", Wait: factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: factory.End}}, admitted)
	if err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// Then G-1 is at review with no agent queued, held by the same run for pr_merged with exit end
	if diff := cmp.Diff(&factory.Move{Station: "review"}, moved); diff != "" {
		t.Errorf("move (-want +got):\n%s", diff)
	}
	d := readG1(t, s)
	if d.Item.Station != "review" || d.Run.ID != runID || len(d.Agents) != 1 || d.WaitFor != factory.WaitPRMerged {
		t.Errorf("item at %q waiting for %q, latest run %+v, %d agents; want review waiting for pr_merged, run %d",
			d.Item.Station, d.WaitFor, d.Run, len(d.Agents), runID)
	}
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil || len(waits) != 1 || waits[0].RunID != runID || waits[0].Next != factory.End {
		t.Errorf("waits = %+v, %v; want G-1 held by run %d to end", waits, err, runID)
	}
}

func TestResumeHeldRun_QueuesTheSameAgentToResumeItsSessionWithThePromptWithoutMoving(t *testing.T) {
	// Given G-1 held at implement by its run of agent 1 in session S
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if err := s.SetRunSession(t.Context(), runID, "S"); err != nil {
		t.Fatal(err)
	}

	// When the held run is resumed with a prompt
	if _, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer the reply.", nil, admitted); err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}

	// Then G-1 stays at implement, no longer waiting, with a queued run of implement 1 resuming S with the prompt
	d := readG1(t, s)
	if d.Item.Station != "implement" || d.WaitFor != "" || d.Run.Status != factory.RunQueued || d.Run.Station != "implement" ||
		d.Run.Number != 1 {
		t.Errorf("item at %q waiting for %q, latest run %+v; want implement, not waiting, with implement 1 queued",
			d.Item.Station, d.WaitFor, d.Run)
	}
	resume, err := s.QueuedResume(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(factory.QueuedResume{Session: "S", Prompt: "Answer the reply."}, resume); diff != "" {
		t.Errorf("queued resume (-want +got):\n%s", diff)
	}
}

func TestResumeHeldRun_KeepsTheStationPromptTheResumedSessionHeldForTheNextVisit(t *testing.T) {
	// Given G-1 held at implement by its claude run in session S, which stored the station prompt P
	s := openRunStore(t)
	runID, finish := heldG1(t, s)
	if err := s.SetRunSession(t.Context(), runID, "S"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunStationPrompt(t.Context(), runID, new("P")); err != nil {
		t.Fatal(err)
	}

	// When the held run is resumed and the resumed run ends done, moving G-1 to review
	if _, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer the reply.", nil, admitted); err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}
	resumedID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindMessage))
	if err != nil {
		t.Fatalf("start resumed run: %v", err)
	}
	if err := s.SetRunProvider(t.Context(), resumedID, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.FinishRunAndMove(t.Context(), resumedID, newEntry(t, factory.KindDone), finish, toReview,
		admitted); err != nil {
		t.Fatalf("FinishRunAndMove: %v", err)
	}

	// Then the next visit to implement finds session S with the known prompt P
	earlier, ok, err := s.EarlierSession(t.Context(), "G", 1, "implement", "claude")
	if err != nil || !ok {
		t.Fatalf("EarlierSession = %v, %v; want a session", ok, err)
	}
	if earlier.Session != "S" || !earlier.PromptKnown || earlier.Prompt != "P" {
		t.Errorf("earlier session = %+v, want S with the known prompt P", earlier)
	}
}

func TestResumeHeldRun_RefusesARunNoLongerHoldingTheWorkItemAndChangesNothing(t *testing.T) {
	// Given G-1 whose held run's wait was settled already
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted); err != nil {
		t.Fatal(err)
	}
	before := readG1(t, s)

	// When the held run is resumed
	_, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer the reply.", nil, admitted)

	// Then it answers ErrNotFound and the work item's seq is unchanged
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if after := readG1(t, s); after.Seq != before.Seq {
		t.Errorf("seq = %d, want %d", after.Seq, before.Seq)
	}
}

func TestResumeHeldRun_PutsTheEventEntryOnTheResumedRunSoAReloadShowsIt(t *testing.T) {
	// Given G-1 held at implement by its run of agent 1
	s := openRunStore(t)
	runID, _ := heldG1(t, s)

	// When the held run is resumed with an event entry
	eventSeq, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer the reply.", nil, admitted)
	if err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}

	// Then reading G-1 and its agent implement 1 again both show the event entry on the queued run
	d := readG1(t, s)
	if len(d.Entries) != 1 || d.Entries[0].Kind != factory.KindEvent || d.Entries[0].Seq != eventSeq {
		t.Errorf("work item entries = %+v, want the event entry at seq %d", d.Entries, eventSeq)
	}
	a, err := s.AgentRun(t.Context(), "G", 1, "implement", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Entries) != 1 || a.Entries[0].Kind != factory.KindEvent {
		t.Errorf("agent entries = %+v, want the event entry", a.Entries)
	}
}

func TestResumeHeldRun_RecordsTheAnsweredCommentsForTheNextWaitOfTheWorkItem(t *testing.T) {
	// Given G-1 resumed for the review comments C1 and C2, whose resumed run finished and is held again
	s := openRunStore(t)
	runID, finish := heldG1(t, s)
	if _, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer.", []string{"C1", "C2"}, admitted); err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}
	resumed, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start resumed run: %v", err)
	}
	if _, _, err := s.FinishRunAndHold(t.Context(), resumed, newEntry(t, factory.KindDone), finish, factory.WaitPersonReply,
		admitted); err != nil {
		t.Fatalf("FinishRunAndHold: %v", err)
	}

	// When listing the waits
	waits, err := s.ListGitHubWaits(t.Context())

	// Then G-1's wait carries C1 and C2 as answered
	if err != nil || len(waits) != 1 {
		t.Fatalf("waits = %+v, %v; want one", waits, err)
	}
	if diff := cmp.Diff([]string{"C1", "C2"}, waits[0].Answered); diff != "" {
		t.Errorf("answered (-want +got):\n%s", diff)
	}
}

func TestResumeHeldRun_CarriesTheReadHeadIntoTheRunResumingTheSession(t *testing.T) {
	// Given G-1 held by its run in session S that last read commit abc
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if err := s.SetRunSession(t.Context(), runID, "S"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReadHead(t.Context(), runID, "abc"); err != nil {
		t.Fatal(err)
	}

	// When the held run is resumed and the resumed run starts
	if _, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer.", nil, admitted); err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}
	resumed, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start resumed run: %v", err)
	}

	// Then the resumed run's read head is abc
	if head, err := s.ReadHead(t.Context(), resumed); err != nil || head != "abc" {
		t.Errorf("read head = %q, %v; want abc", head, err)
	}
}

func TestResumeHeldRun_LeavesTheReadHeadEmptyForARunWithoutASessionToResume(t *testing.T) {
	// Given G-1 held by its run without a session that last read commit abc
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if err := s.SetReadHead(t.Context(), runID, "abc"); err != nil {
		t.Fatal(err)
	}

	// When the held run is resumed and the resumed run starts
	if _, _, err := s.ResumeHeldRun(t.Context(), runID, eventEntry(t), "Answer.", nil, admitted); err != nil {
		t.Fatalf("ResumeHeldRun: %v", err)
	}
	resumed, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start resumed run: %v", err)
	}

	// Then the resumed run has read no commit
	if head, err := s.ReadHead(t.Context(), resumed); err != nil || head != "" {
		t.Errorf("read head = %q, %v; want none", head, err)
	}
}

func signInNeededEntry(t *testing.T, server string) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(factory.KindEvent, factory.EventData{
		Event: factory.EventSignInNeeded, Server: server, At: "2026-12-16T10:00:00Z",
	}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestHoldRunForSignIn_KeepsTheWaitOfAWorkItemAlreadyWaitingAndQueuesTheSecondRunWithItsEntry(t *testing.T) {
	// Given G-1 with a running main-line run held for a sign-in to sentry, and a running spawned run
	s := openRunStore(t)
	main := startMainRun(t, s, "G", 1)
	spawned := spawnRunning(t, s, main, "review")
	_, _, firstHeld, err := s.HoldRunForSignIn(t.Context(), main, signInNeededEntry(t, "sentry"), "sentry", "", admitted)
	if err != nil {
		t.Fatalf("hold the main-line run: %v", err)
	}

	// When the spawned run is held for a sign-in to linear
	eventSeq, _, secondHeld, err := s.HoldRunForSignIn(t.Context(), spawned, signInNeededEntry(t, "linear"), "linear",
		"", admitted)
	if err != nil {
		t.Fatalf("hold the spawned run: %v", err)
	}

	// Then G-1 still waits for sentry held by the main-line run, only the first hold held it, the spawned run is queued
	// with its sign_in_needed entry of linear, and it is not listed to start
	waits, err := s.ListGitHubWaits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range waits {
		got = append(got, fmt.Sprintf("%s %s run %d", w.WaitFor, w.Server, w.RunID))
	}
	want := []string{fmt.Sprintf("%s sentry run %d", factory.WaitMCPSignIn, main)}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
	if !firstHeld || secondHeld {
		t.Errorf("held = %v, %v; want true, false", firstHeld, secondHeld)
	}
	runs, err := s.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID == spawned && r.Status != factory.RunQueued {
			t.Errorf("spawned run status = %s, want queued", r.Status)
		}
	}
	entries, err := s.RunEntries(t.Context(), spawned)
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1]
	var data factory.EventData
	if err := json.Unmarshal(last.Data, &data); err != nil || last.Seq != eventSeq ||
		data.Event != factory.EventSignInNeeded || data.Server != "linear" {
		t.Errorf("last entry of the spawned run = %+v (%v), want its sign_in_needed of linear at seq %d", last, err,
			eventSeq)
	}
	queued, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 0 {
		t.Errorf("queued spawns to start = %+v, want none while G-1 waits", queued)
	}
}

func TestHoldRunForSignIn_KeepsASpawnHeldDuringAnotherWaitFromStartingUntilThatWaitEnds(t *testing.T) {
	// Given G-1 whose main-line run spawned a running review and finished, held for pr_merged, and the review held for
	// a sign-in to sentry
	s := openRunStore(t)
	main := startMainRun(t, s, "G", 1)
	spawned := spawnRunning(t, s, main, "review")
	finish := factory.Finish{Summary: "Done.", Short: "done", Outcome: "approve", Next: "review"}
	if _, _, err := s.FinishRunAndHold(t.Context(), main, newEntry(t, factory.KindDone), finish, factory.WaitPRMerged,
		admitted); err != nil {
		t.Fatalf("FinishRunAndHold: %v", err)
	}
	if _, _, _, err := s.HoldRunForSignIn(t.Context(), spawned, signInNeededEntry(t, "sentry"), "sentry", "",
		admitted); err != nil {
		t.Fatalf("hold the spawned run: %v", err)
	}

	// When listing the queued spawns twice, and again after the pr_merged wait ends
	var during [][]int64
	for range 2 {
		during = append(during, queuedSpawnIDs(t, s))
	}
	if _, _, _, err := s.SettleWait(t.Context(), main, eventEntry(t), toReview, admitted); err != nil {
		t.Fatalf("SettleWait: %v", err)
	}
	after := queuedSpawnIDs(t, s)

	// Then the review is not listed while G-1 waits for pr_merged, and is listed once that wait ends
	if diff := cmp.Diff([][]int64{nil, nil}, during); diff != "" {
		t.Errorf("queued spawns during the wait (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]int64{spawned}, after); diff != "" {
		t.Errorf("queued spawns after the wait (-want +got):\n%s", diff)
	}
}

func queuedSpawnIDs(t *testing.T, s *Store) []int64 {
	t.Helper()
	queued, err := s.ListQueuedSpawns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, q := range queued {
		ids = append(ids, q.ID)
	}
	return ids
}
