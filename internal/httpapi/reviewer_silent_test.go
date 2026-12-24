package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/run"
)

// heldForApprovalAskedTwice holds G-1, with PR #12, for a person's approval at start, and records two review requests
// of coderabbitai[bot], two tries an hour apart, the last at last.
func heldForApprovalAskedTwice(t *testing.T, f fixture, last time.Time) int64 {
	t.Helper()
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	done := entry(t, run.KindDone, run.EndData{At: "2026-12-16T09:00:00Z", Text: "Done.", Next: "review"}, start)
	if _, _, err := f.store.FinishRunAndHold(t.Context(), runID, done, run.Finish{Short: "done", Next: "review"},
		run.WaitPersonApproval, start); err != nil {
		t.Fatalf("hold: %v", err)
	}
	for _, at := range []time.Time{last.Add(-time.Hour), last} {
		request := run.ReviewRequestPost{
			Repo: "acme/widgets", Reviewer: "coderabbitai[bot]", Tries: 2, Every: time.Hour, At: at,
		}
		if err := f.store.AddReviewRequest(t.Context(), runID, request); err != nil {
			t.Fatalf("add review request: %v", err)
		}
	}
	return runID
}

func reviewerSilentOfG1(t *testing.T, f fixture) string {
	t.Helper()
	code, body := getAuthed(t, f, "/api/work-items/G-1")
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", code, body)
	}
	return decodeDetail(t, body).ReviewerSilent
}

func TestGetWorkItem_NamesTheSilentReviewerOnceTheLastTryIsAnIntervalOld(t *testing.T) {
	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last an hour before now
	f := newServer(t)
	heldForApprovalAskedTwice(t, f, f.clock.now().Add(-time.Hour))

	// When getting G-1
	got := reviewerSilentOfG1(t, f)

	// Then it names the reviewer as silent
	if got != "coderabbitai[bot]" {
		t.Errorf("reviewerSilent = %q, want coderabbitai[bot]", got)
	}
}

func TestGetWorkItem_NamesNoSilentReviewerBeforeTheLastTryIsAnIntervalOld(t *testing.T) {
	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last a minute short of an hour ago
	f := newServer(t)
	heldForApprovalAskedTwice(t, f, f.clock.now().Add(-59*time.Minute))

	// When getting G-1
	got := reviewerSilentOfG1(t, f)

	// Then it names no silent reviewer
	if got != "" {
		t.Errorf("reviewerSilent = %q, want none", got)
	}
}

func TestGetWorkItem_NamesNoSilentReviewerOnceTheReviewerGaveAVerdictOnTheHead(t *testing.T) {
	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last an hour before now, and
	// the reviewer's verdict on the head seen since
	f := newServer(t)
	runID := heldForApprovalAskedTwice(t, f, f.clock.now().Add(-time.Hour))
	if err := f.store.AddReviewerVerdict(t.Context(), runID, "coderabbitai[bot]", "abc", f.clock.now()); err != nil {
		t.Fatalf("add verdict: %v", err)
	}

	// When getting G-1
	got := reviewerSilentOfG1(t, f)

	// Then it names no silent reviewer
	if got != "" {
		t.Errorf("reviewerSilent = %q, want none", got)
	}
}

func TestListWorkItems_NamesTheSilentReviewerOfASpentHold(t *testing.T) {
	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last an hour before now
	f := newServer(t)
	heldForApprovalAskedTwice(t, f, f.clock.now().Add(-time.Hour))

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 names the reviewer as silent
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	items := decodeWorkItems(t, body).Items
	if len(items) != 1 || items[0].ReviewerSilent != "coderabbitai[bot]" {
		t.Errorf("items = %+v, want G-1 with reviewerSilent coderabbitai[bot]", items)
	}
}
