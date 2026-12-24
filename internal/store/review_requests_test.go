package store

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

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
		if err := s.AddReviewRequest(t.Context(), runID, "acme/widgets", at); err != nil {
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
	if err := s.AddReviewRequest(t.Context(), runID, "acme/widgets", at); err != nil {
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
		if err := s.AddReviewRequest(t.Context(), runID, "acme/widgets", at); err != nil {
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
	if err := s.AddReviewRequest(t.Context(), runID, "acme/widgets", admitted.Add(time.Hour)); err != nil {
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
