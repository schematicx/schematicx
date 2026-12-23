package store

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/run"
)

func TestRunReview_AnswersTheReviewARunPostedOnACommit(t *testing.T) {
	// Given a run of G-1 that posted a review requesting changes on abc123
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	posted := run.PostedReview{
		Identity: "altair", Login: "altair-bot", Verdict: "request_changes", Commit: "abc123", ReviewID: 80,
		URL: "https://github.com/acme/widgets/pull/12#pullrequestreview-80", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
	if err := s.SaveRunReview(t.Context(), runID, posted); err != nil {
		t.Fatalf("add review: %v", err)
	}

	// When reading the run's review on abc123 and on def456
	got, found, err := s.RunReview(t.Context(), runID, "abc123")
	if err != nil {
		t.Fatalf("read review on abc123: %v", err)
	}
	_, foundOther, err := s.RunReview(t.Context(), runID, "def456")
	if err != nil {
		t.Fatalf("read review on def456: %v", err)
	}

	// Then abc123 answers the posted review and def456 none
	if !found {
		t.Fatal("review on abc123 not found")
	}
	if diff := cmp.Diff(posted, got); diff != "" {
		t.Errorf("review (-want +got):\n%s", diff)
	}
	if foundOther {
		t.Error("review on def456 found, want none")
	}
}
