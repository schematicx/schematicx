package sqlite

import (
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"

	"github.com/google/go-cmp/cmp"
)

func TestRunReview_AnswersTheReviewARunPostedOnACommit(t *testing.T) {
	// Given a run of G-1 that posted a review requesting changes on abc123
	s := openRunStore(t)
	runID := startRun(t, s, 1)
	posted := factory.PostedReview{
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

func TestReviewVerdicts_AnswersEachIdentitysLatestApproveOrRequestChangesAcrossRunsAndCommits(t *testing.T) {
	// Given G-1 with one run where altair approved abc then commented on def, one where polaris approved abc then
	// requested changes on def, one whose review as vega is still being posted, and G-2's run where sirius approved
	s := openRunStore(t)
	if _, err := s.InsertWorkItem(t.Context(), newWorkItem("g", "acme/widgets", 8, admitted)); err != nil {
		t.Fatalf("insert G-2: %v", err)
	}
	altair, polaris, vega, other := startRun(t, s, 1), startRun(t, s, 1), startRun(t, s, 1), startRun(t, s, 2)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	reviews := []struct {
		runID int64
		factory.PostedReview
	}{
		{altair, factory.PostedReview{Identity: "altair", Verdict: "approve", Commit: "abc", ReviewID: 1, At: at}},
		{polaris, factory.PostedReview{Identity: "polaris", Verdict: "approve", Commit: "abc", ReviewID: 2, At: at}},
		{altair, factory.PostedReview{Identity: "altair", Verdict: "comment", Commit: "def", ReviewID: 3, At: at.Add(time.Hour)}},
		{polaris, factory.PostedReview{
			Identity: "polaris", Verdict: "request_changes", Commit: "def", ReviewID: 4,
			At: at.Add(time.Hour),
		}},
		{vega, factory.PostedReview{Identity: "vega", Verdict: "approve", Commit: "ghi", At: at.Add(time.Hour)}},
		{other, factory.PostedReview{Identity: "sirius", Verdict: "approve", Commit: "abc", ReviewID: 5, At: at}},
	}
	for _, r := range reviews {
		if err := s.SaveRunReview(t.Context(), r.runID, r.PostedReview); err != nil {
			t.Fatalf("save review: %v", err)
		}
	}

	// When reading the verdicts of G-1 through its run as vega
	got, err := s.ReviewVerdicts(t.Context(), vega)
	// Then altair still approves and polaris requests changes, with no verdict for vega or sirius
	if err != nil {
		t.Fatalf("ReviewVerdicts: %v", err)
	}
	want := map[string]string{"altair": "approve", "polaris": "request_changes"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("verdicts (-want +got):\n%s", diff)
	}
}
