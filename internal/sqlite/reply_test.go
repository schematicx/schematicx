package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// waitingRun starts G-1's run and parks it with a question, so the work item is at seq 3.
func waitingRun(t *testing.T, s *Store) int64 {
	t.Helper()
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if _, _, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?"); err != nil {
		t.Fatalf("park run: %v", err)
	}
	return runID
}

func replyEntry(t *testing.T, text string) factory.Entry {
	t.Helper()
	e, err := factory.NewEntry(factory.KindReply, factory.ReplyData{Text: text, At: formatTime(admitted)}, admitted)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestReplyToRun_AppendsTheReplyEntryAndListsTheRunAsReplied(t *testing.T) {
	// Given G-1 whose run waits with a question, at seq 3
	s := openRunStore(t)
	runID := waitingRun(t, s)

	// When replying to agent implement 1
	seq, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil)
	if err != nil {
		t.Fatalf("ReplyToRun: %v", err)
	}

	// Then the reply entry is at seq 4, the run still waits, and it is listed as replied with its reply
	d := readG1(t, s)
	last := d.Entries[len(d.Entries)-1]
	if seq != 4 || last.Kind != factory.KindReply || last.Seq != 4 || d.Run.Status != factory.RunWaiting {
		t.Errorf("seq %d, last entry %s at %d, run %s; want 4, reply at 4, waiting", seq, last.Kind, last.Seq,
			d.Run.Status)
	}
	replied, err := s.ListRepliedRuns(t.Context())
	if err != nil {
		t.Fatalf("ListRepliedRuns: %v", err)
	}
	if len(replied) != 1 || replied[0].ID != runID || replied[0].Reply != "Blue." || replied[0].Item.Ref() != "G-1" {
		t.Errorf("replied = %+v, want run %d of G-1 with the reply Blue.", replied, runID)
	}
}

func TestReplyToRun_RefusesARunThatIsNotWaiting(t *testing.T) {
	// Given G-1 whose run ended failed
	s := openRunStore(t)
	failedRun(t, s)

	// When replying to its agent
	_, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil)

	// Then it answers ErrStatusDiffers and no reply entry is stored
	if !errors.Is(err, factory.ErrStatusDiffers) {
		t.Errorf("ReplyToRun = %v, want ErrStatusDiffers", err)
	}
	if d := readG1(t, s); len(d.Entries) != 1 {
		t.Errorf("entries = %d, want only the first", len(d.Entries))
	}
}

func TestReplyToRun_RefusesASecondReplyWhileTheFirstIsPending(t *testing.T) {
	// Given G-1 whose waiting run has a pending reply
	s := openRunStore(t)
	waitingRun(t, s)
	if _, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil); err != nil {
		t.Fatalf("first reply: %v", err)
	}

	// When replying again
	_, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Red."), "Red.", nil)

	// Then it answers ErrStatusDiffers
	if !errors.Is(err, factory.ErrStatusDiffers) {
		t.Errorf("ReplyToRun = %v, want ErrStatusDiffers", err)
	}
}

func TestReplyToRun_AnswersErrNotFoundForAnUnknownWorkItemOrAgent(t *testing.T) {
	// Given G-1 whose run waits
	s := openRunStore(t)
	waitingRun(t, s)

	// When replying to an unknown work item and to an unknown agent
	_, _, unknownItem := s.ReplyToRun(t.Context(), "g", 9, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil)
	_, _, unknownAgent := s.ReplyToRun(t.Context(), "g", 1, "implement", 2, replyEntry(t, "Blue."), "Blue.", nil)

	// Then both answer ErrNotFound
	if !errors.Is(unknownItem, ErrNotFound) || !errors.Is(unknownAgent, ErrNotFound) {
		t.Errorf("ReplyToRun = %v, %v; want ErrNotFound for both", unknownItem, unknownAgent)
	}
}

func TestListRepliedRuns_ListsOldestReplyFirstAndLeavesOutRunsWithoutAReply(t *testing.T) {
	// Given waiting runs of G-1, G-2 and G-3, where G-2 got a reply before G-1 and G-3 got none
	s := openRunStore(t)
	for issue := 8; issue <= 9; issue++ {
		if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", issue, admitted)); err != nil {
			t.Fatalf("insert work item: %v", err)
		}
	}
	runIDs := map[int]int64{}
	for number := 1; number <= 3; number++ {
		id, _, err := s.StartRun(t.Context(), "g", number, admitted, newEntry(t, factory.KindIssue))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		if _, _, err := s.ParkRun(t.Context(), id, questionEntry(t, "Q?"), "Q?"); err != nil {
			t.Fatalf("park run: %v", err)
		}
		runIDs[number] = id
	}
	later := replyEntry(t, "Later.")
	later.At = admitted.Add(time.Minute)
	if _, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, later, "Later.", nil); err != nil {
		t.Fatalf("reply to G-1: %v", err)
	}
	if _, _, err := s.ReplyToRun(t.Context(), "g", 2, "implement", 1, replyEntry(t, "Sooner."), "Sooner.", nil); err != nil {
		t.Fatalf("reply to G-2: %v", err)
	}

	// When listing the replied runs
	replied, err := s.ListRepliedRuns(t.Context())
	if err != nil {
		t.Fatalf("ListRepliedRuns: %v", err)
	}

	// Then G-2's run comes first, then G-1's, and G-3's is not there
	var got []int64
	for _, r := range replied {
		got = append(got, r.ID)
	}
	if diff := cmp.Diff([]int64{runIDs[2], runIDs[1]}, got); diff != "" {
		t.Errorf("replied runs (-want +got):\n%s", diff)
	}
}

func TestResumeRun_MovesTheRepliedRunToRunningAndOffTheRepliedList(t *testing.T) {
	// Given G-1 whose waiting run has a pending reply and an MCP token, at seq 4
	s := openRunStore(t)
	runID := waitingRun(t, s)
	if err := s.SetRunMCPTokenHash(t.Context(), runID, "old"); err != nil {
		t.Fatalf("set token: %v", err)
	}
	if _, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When resuming it
	seq, err := s.ResumeRun(t.Context(), runID)
	if err != nil {
		t.Fatalf("ResumeRun: %v", err)
	}

	// Then it runs at seq 5, no replied run is left, and its earlier MCP token finds no running run
	if d := readG1(t, s); seq != 5 || d.Seq != 5 || d.Run.Status != factory.RunRunning {
		t.Errorf("seq %d, work item seq %d, run %s; want 5, 5, running", seq, d.Seq, d.Run.Status)
	}
	if replied, err := s.ListRepliedRuns(t.Context()); err != nil || len(replied) != 0 {
		t.Errorf("replied = %+v, %v; want none", replied, err)
	}
	if _, found, err := s.LiveRunByMCPTokenHash(t.Context(), "old"); err != nil || found {
		t.Errorf("run by old token found = %v, %v; want not found", found, err)
	}
}

func TestResumeRun_RefusesAWaitingRunWithoutAReply(t *testing.T) {
	// Given G-1 whose run waits with no reply
	s := openRunStore(t)
	runID := waitingRun(t, s)

	// When resuming it
	_, err := s.ResumeRun(t.Context(), runID)

	// Then it answers ErrNotFound and the run still waits
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ResumeRun = %v, want ErrNotFound", err)
	}
	if d := readG1(t, s); d.Run.Status != factory.RunWaiting {
		t.Errorf("run = %s, want waiting", d.Run.Status)
	}
}

func TestResumeRun_StartsTheResumedRunWithAnEmptyFinishBox(t *testing.T) {
	// Given G-1's run whose box holds two outcome refusals, parked with a question and replied to
	s := openRunStore(t)
	runID := runningRun(t, s)
	if err := s.SetRunFinishBox(t.Context(), runID, factory.FinishBox{Refusals: 2}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?"); err != nil {
		t.Fatalf("park run: %v", err)
	}
	if _, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When resuming it
	if _, err := s.ResumeRun(t.Context(), runID); err != nil {
		t.Fatalf("ResumeRun: %v", err)
	}

	// Then the running run's box is empty, as the resumed turn's agent has refused nothing yet
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Parked || got.Box.Refusals != 0 {
		t.Errorf("resume = %+v, want running with an empty box", got)
	}
}

func TestResumeRun_StartsTheResumedRunUnremindedWithoutAFallback(t *testing.T) {
	// Given G-1's run whose agent was reminded and which keeps a fallback prompt, parked with a question and replied to
	s := openRunStore(t)
	runID := runningRun(t, s)
	if err := s.SetRunReminded(t.Context(), runID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunFallback(t.Context(), runID, "Start afresh."); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ParkRun(t.Context(), runID, questionEntry(t, "Which colour?"), "Which colour?"); err != nil {
		t.Fatalf("park run: %v", err)
	}
	if _, _, err := s.ReplyToRun(t.Context(), "g", 1, "implement", 1, replyEntry(t, "Blue."), "Blue.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When resuming it
	if _, err := s.ResumeRun(t.Context(), runID); err != nil {
		t.Fatalf("ResumeRun: %v", err)
	}

	// Then the resumed run was not reminded and has no fallback, as its resumed turn's agent was not reminded yet
	got, err := s.RunResume(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminded || got.Fallback != "" {
		t.Errorf("reminded %v, fallback %q; want false and none", got.Reminded, got.Fallback)
	}
}
