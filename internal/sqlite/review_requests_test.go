package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

// request is a review request posted at at on the hold of G-1 that heldG1 began, in acme/widgets asking CodeRabbit,
// two tries an hour apart.
func request(at time.Time) factory.ReviewRequestPost {
	return factory.ReviewRequestPost{
		HeldAt: admitted, Repo: "acme/widgets", Reviewer: "coderabbitai[bot]", Tries: 2, Every: time.Hour, At: at,
	}
}

func TestListGitHubWaits_SaysTheHoldBeganWhenTheHeldRunEnded(t *testing.T) {
	// Given G-1 held after its run ended at admitted
	s := openRunStore(t)
	heldG1(t, s)

	// When listing the waits
	waits, err := s.ListGitHubWaits(t.Context())
	// Then G-1's hold began at admitted
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || !waits[0].HeldAt.Equal(admitted) {
		t.Errorf("waits = %+v, want one held at %s", waits, admitted)
	}
}

func TestReviewRequests_ListsTheRequestsRecordedForTheHoldOldestFirst(t *testing.T) {
	// Given G-1 held, with two review requests recorded out of order
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	later, earlier := admitted.Add(2*time.Hour), admitted.Add(time.Hour)
	for _, at := range []time.Time{later, earlier} {
		if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
			t.Fatalf("AddReviewRequest: %v", err)
		}
	}

	// When listing the hold's review requests
	got, err := s.ReviewRequests(t.Context(), runID)
	// Then both are listed, the earlier first
	if err != nil {
		t.Fatalf("ReviewRequests: %v", err)
	}
	if diff := cmp.Diff([]time.Time{earlier, later}, got); diff != "" {
		t.Errorf("review requests (-want +got):\n%s", diff)
	}
}

func TestReviewRequests_KeepsTheRequestsAfterTheHoldEnds(t *testing.T) {
	// Given G-1 held with one review request recorded
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	at := admitted.Add(time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}

	// When the wait is settled
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted.Add(2*time.Hour)); err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// Then the request is still recorded for the run
	got, err := s.ReviewRequests(t.Context(), runID)
	if err != nil {
		t.Fatalf("ReviewRequests: %v", err)
	}
	if diff := cmp.Diff([]time.Time{at}, got); diff != "" {
		t.Errorf("review requests (-want +got):\n%s", diff)
	}
}

func TestLatestReviewRequest_IsTheLatestInTheRepoEvenAfterItsHoldEnded(t *testing.T) {
	// Given G-1 held with two review requests recorded in acme/widgets, then its wait settled
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	earlier, later := admitted.Add(time.Hour), admitted.Add(2*time.Hour)
	for _, at := range []time.Time{later, earlier} {
		if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
			t.Fatalf("AddReviewRequest: %v", err)
		}
	}
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), toReview, admitted.Add(3*time.Hour)); err != nil {
		t.Fatalf("SettleWait: %v", err)
	}

	// When asking for the repo's latest request, named in another case
	got, found, err := s.LatestReviewRequest(t.Context(), "Acme/Widgets")
	// Then it is the later one
	if err != nil {
		t.Fatalf("LatestReviewRequest: %v", err)
	}
	if !found || !got.Equal(later) {
		t.Errorf("latest = %s, found %t; want %s", got, found, later)
	}
}

func TestLatestReviewRequest_FindsNoneInARepoWithoutRequests(t *testing.T) {
	// Given G-1 held with one review request recorded in acme/widgets
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	if err := s.AddReviewRequest(t.Context(), runID, request(admitted.Add(time.Hour))); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}

	// When asking for the latest request of another repo
	_, found, err := s.LatestReviewRequest(t.Context(), "acme/gadgets")
	// Then there is none
	if err != nil {
		t.Fatalf("LatestReviewRequest: %v", err)
	}
	if found {
		t.Error("found a request in acme/gadgets, want none")
	}
}

func TestReviewAskings_CountsTheHoldsRequestsAndKeepsTheLatestsSettings(t *testing.T) {
	// Given G-1 held with two review requests recorded, the later naming three tries every 30 minutes
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	first, last := admitted.Add(time.Hour), admitted.Add(2*time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(first)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}
	later := factory.ReviewRequestPost{
		HeldAt: admitted, Repo: "acme/widgets", Reviewer: "alice", Tries: 3, Every: 30 * time.Minute, At: last,
	}
	if err := s.AddReviewRequest(t.Context(), runID, later); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then it was asked twice, the last at the later request with its reviewer, tries and interval, and not reviewed
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	want := map[int64]factory.ReviewAsking{runID: {
		Reviewer: "alice", Asked: 2, Tries: 3, Every: 30 * time.Minute, LastAsked: last,
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("askings (-want +got):\n%s", diff)
	}
}

func TestReviewAskings_SaysReviewedOnceAVerdictIsSeenAfterTheLastRequest(t *testing.T) {
	// Given G-1 held with one review request, and the reviewer's verdict seen on its head an hour later
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	at := admitted.Add(time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}
	if err := s.SetReviewHead(t.Context(), runID, "abc"); err != nil {
		t.Fatalf("SetReviewHead: %v", err)
	}
	if err := s.AddReviewerVerdict(t.Context(), runID, "coderabbitai[bot]", "abc", at.Add(time.Hour)); err != nil {
		t.Fatalf("AddReviewerVerdict: %v", err)
	}

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then it is reviewed
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if !got[runID].Reviewed {
		t.Errorf("asking = %+v, want it reviewed", got[runID])
	}
}

func TestReviewAskings_LeavesItUnreviewedWhenTheVerdictIsOnAnotherHeadThanTheLastSeen(t *testing.T) {
	// Given G-1 held with one review request, the reviewer's verdict seen on head abc, and then head def seen
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	at := admitted.Add(time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}
	if err := s.SetReviewHead(t.Context(), runID, "abc"); err != nil {
		t.Fatalf("SetReviewHead: %v", err)
	}
	if err := s.AddReviewerVerdict(t.Context(), runID, "coderabbitai[bot]", "abc", at.Add(time.Hour)); err != nil {
		t.Fatalf("AddReviewerVerdict: %v", err)
	}
	if err := s.SetReviewHead(t.Context(), runID, "def"); err != nil {
		t.Fatalf("SetReviewHead: %v", err)
	}

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then it is not reviewed
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if got[runID].Reviewed {
		t.Errorf("asking = %+v, want it not reviewed", got[runID])
	}
}

func TestReviewAskings_LeavesOutAHoldNeverAsked(t *testing.T) {
	// Given G-1 held with no review request
	s := openRunStore(t)
	runID, _ := heldG1(t, s)

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then there is none
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("askings = %+v, want none", got)
	}
}

func TestWorkItemDetail_CarriesTheReviewAskingOfTheHold(t *testing.T) {
	// Given G-1 held with one review request
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	at := admitted.Add(time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}

	// When reading G-1 and listing the work items
	d, err := s.WorkItemDetail(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("WorkItemDetail: %v", err)
	}
	items, err := s.ListWorkItemsWithRuns(t.Context())
	if err != nil {
		t.Fatalf("ListWorkItemsWithRuns: %v", err)
	}

	// Then both carry the asking: once, of two tries, an hour apart
	want := &factory.ReviewAsking{Reviewer: "coderabbitai[bot]", Asked: 1, Tries: 2, Every: time.Hour, LastAsked: at}
	if diff := cmp.Diff(want, d.ReviewAsking); diff != "" {
		t.Errorf("detail asking (-want +got):\n%s", diff)
	}
	if len(items) != 1 {
		t.Fatalf("items = %+v, want G-1", items)
	}
	if diff := cmp.Diff(want, items[0].ReviewAsking); diff != "" {
		t.Errorf("list asking (-want +got):\n%s", diff)
	}
}

// heldAgainAtMerge settles G-1's hold of run runID at at into the merge station, held there for a person's approval.
func heldAgainAtMerge(t *testing.T, s *Store, runID int64, at time.Time) {
	t.Helper()
	to := factory.Arrival{Station: "merge", Wait: factory.WaitStation{WaitFor: factory.WaitPersonApproval, Next: "end"}}
	if _, _, _, err := s.SettleWait(t.Context(), runID, eventEntry(t), to, at); err != nil {
		t.Fatalf("SettleWait: %v", err)
	}
}

func TestListGitHubWaits_SaysAHoldInALaterWaitStationBeganWhenTheWorkItemMovedThere(t *testing.T) {
	// Given G-1 held after its run ended at admitted, then settled into a wait station two hours later
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	moved := admitted.Add(2 * time.Hour)
	heldAgainAtMerge(t, s, runID, moved)

	// When listing the waits
	waits, err := s.ListGitHubWaits(t.Context())
	// Then G-1's hold began when it moved
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || !waits[0].HeldAt.Equal(moved) {
		t.Errorf("waits = %+v, want one held at %s", waits, moved)
	}
}

func TestReviewAskings_LeavesOutTheRequestsOfAnEarlierHoldOfTheSameRun(t *testing.T) {
	// Given G-1 held with two review requests recorded, then settled into another wait station held for approval
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	for _, at := range []time.Time{admitted.Add(time.Hour), admitted.Add(2 * time.Hour)} {
		if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
			t.Fatalf("AddReviewRequest: %v", err)
		}
	}
	heldAgainAtMerge(t, s, runID, admitted.Add(3*time.Hour))

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then the new hold was never asked
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("askings = %+v, want none", got)
	}
}

func TestAddReviewRequest_RecordsNothingOnceTheHoldEnded(t *testing.T) {
	// Given G-1 held since admitted, then settled an hour later into another wait station held by the same run
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	heldAgainAtMerge(t, s, runID, admitted.Add(time.Hour))

	// When recording a review request on the hold that began at admitted
	err := s.AddReviewRequest(t.Context(), runID, request(admitted.Add(2*time.Hour)))

	// Then it is refused as an ended hold and nothing is recorded
	if !errors.Is(err, factory.ErrHoldEnded) {
		t.Errorf("AddReviewRequest = %v, want ErrHoldEnded", err)
	}
	if got, err := s.ReviewRequests(t.Context(), runID); err != nil || len(got) != 0 {
		t.Errorf("review requests = %v, %v; want none", got, err)
	}
}

func TestReviewAskings_SaysReviewedWhenTheReviewersVerdictIsOnAHeadAnotherReviewerAlsoReviewed(t *testing.T) {
	// Given G-1 held with one review request of CodeRabbit on head abc, and verdicts on abc seen from alice, then
	// CodeRabbit
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	at := admitted.Add(time.Hour)
	if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}
	if err := s.SetReviewHead(t.Context(), runID, "abc"); err != nil {
		t.Fatalf("SetReviewHead: %v", err)
	}
	for i, reviewer := range []string{"alice", "coderabbitai[bot]"} {
		if err := s.AddReviewerVerdict(t.Context(), runID, reviewer, "abc", at.Add(time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatalf("AddReviewerVerdict: %v", err)
		}
	}

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then it is reviewed
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if !got[runID].Reviewed {
		t.Errorf("asking = %+v, want it reviewed", got[runID])
	}
}

func TestReviewAskings_NeverGivesAShorterIntervalThanTheRequestNamed(t *testing.T) {
	// Given G-1 held with one review request every 60.5 seconds
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	every := 60*time.Second + 500*time.Millisecond
	post := request(admitted.Add(time.Hour))
	post.Every = every
	if err := s.AddReviewRequest(t.Context(), runID, post); err != nil {
		t.Fatalf("AddReviewRequest: %v", err)
	}

	// When reading the hold's asking
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	// Then its interval is at least 60.5 seconds
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if got[runID].Every < every {
		t.Errorf("every = %s, want at least %s", got[runID].Every, every)
	}
}

func TestSetReviewLimits_SetsTheTriesAndIntervalOfTheHoldsAsking(t *testing.T) {
	// Given G-1 held with two review requests, two tries an hour apart
	s := openRunStore(t)
	runID, _ := heldG1(t, s)
	for _, at := range []time.Time{admitted.Add(time.Hour), admitted.Add(2 * time.Hour)} {
		if err := s.AddReviewRequest(t.Context(), runID, request(at)); err != nil {
			t.Fatalf("AddReviewRequest: %v", err)
		}
	}

	// When setting its limits to five tries two hours apart
	if err := s.SetReviewLimits(t.Context(), runID, 5, 2*time.Hour); err != nil {
		t.Fatalf("SetReviewLimits: %v", err)
	}

	// Then the hold's asking has them, still asked twice
	got, err := s.ReviewAskings(t.Context(), []int64{runID})
	if err != nil {
		t.Fatalf("ReviewAskings: %v", err)
	}
	if a := got[runID]; a.Tries != 5 || a.Every != 2*time.Hour || a.Asked != 2 {
		t.Errorf("asking = %+v, want asked 2 of 5 tries, 2h apart", a)
	}
}
