package store

import (
	"errors"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/run"
)

func finishReview(t *testing.T, s *Store, reviewedHead string) int64 {
	t.Helper()
	runID := startRun(t, s, 1)
	if _, _, err := s.EndRunWithEntry(t.Context(), runID, newEntry(t, factory.KindDone), factory.RunDone, "",
		factory.Finish{Summary: "Reviewed.", ReviewedHead: reviewedHead}, admitted); err != nil {
		t.Fatalf("finish review %d: %v", runID, err)
	}
	return runID
}

func TestMoveReviewedHead_RefusesAReviewThatIsNoLongerTheLatestWithoutHistory(t *testing.T) {
	// Given G-1 whose review passed at abc123, then a newer review of it that finished without passing
	s := openRunStore(t)
	older := finishReview(t, s, "abc123")
	newer := finishReview(t, s, "")
	history := &factory.HistoryEntry{At: admitted, Connection: "My laptop", Action: "accepted head", Reason: "Rebased"}

	// When moving the older review's reviewed head to def456
	err := s.MoveReviewedHead(t.Context(), older, "abc123", "def456", func(factory.Run) bool { return true }, history)

	// Then it is refused naming the newer review, the head stays abc123 and no history is added
	var refused *run.NewerReviewError
	if !errors.As(err, &refused) || refused.Latest.ID != newer {
		t.Fatalf("err = %v, want a *run.NewerReviewError naming run %d", err, newer)
	}
	runs, err := s.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if runs[0].Finish.ReviewedHead != "abc123" {
		t.Errorf("older review's reviewed head = %q, want abc123", runs[0].Finish.ReviewedHead)
	}
	entries, err := s.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("history = %+v, want none", entries)
	}
}
