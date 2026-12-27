package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// heldForApprovalAskedTwice holds G-1, with PR #12, for a person's approval two hours before last, and records two
// review requests of coderabbitai[bot], two tries an hour apart, the last at last.
func heldForApprovalAskedTwice(t *testing.T, f fixture, last time.Time) int64 {
	t.Helper()
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	held := last.Add(-2 * time.Hour)
	done := entry(t, factory.KindDone, factory.EndData{At: held.Format(time.RFC3339), Text: "Done.", Next: "review"}, held)
	if _, _, err := f.store.FinishRunAndHold(t.Context(), runID, done, factory.Finish{Short: "done", Next: "review"},
		factory.WaitPersonApproval, held); err != nil {
		t.Fatalf("hold: %v", err)
	}
	for _, at := range []time.Time{last.Add(-time.Hour), last} {
		request := factory.ReviewRequestPost{
			HeldAt: held, Repo: "acme/widgets", Reviewer: "coderabbitai[bot]", Tries: 2, Every: time.Hour, At: at,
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
	t.Parallel()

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
	t.Parallel()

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
	t.Parallel()

	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last an hour before now, and
	// the reviewer's verdict on the head seen since
	f := newServer(t)
	runID := heldForApprovalAskedTwice(t, f, f.clock.now().Add(-time.Hour))
	if err := f.store.SetReviewHead(t.Context(), runID, "abc"); err != nil {
		t.Fatalf("set head: %v", err)
	}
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
	t.Parallel()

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

func TestGetWorkItem_NamesNoSilentReviewerOnceTheSpentHoldMovesOnToAMergeHold(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 held for approval, its reviewer asked its two tries, the last two hours before now, and
	// its hold then approved into a station held until the PR is merged
	f := newServer(t)
	runID := heldForApprovalAskedTwice(t, f, f.clock.now().Add(-2*time.Hour))
	approved := entry(t, factory.KindEvent, factory.EventData{Event: factory.EventApproved, PR: 12, At: "2026-12-16T10:00:00Z"},
		f.clock.now().Add(-time.Hour))
	to := factory.Arrival{Station: "merge", Wait: factory.WaitStation{WaitFor: factory.WaitPRMerged, Next: "end"}}
	if _, _, _, err := f.store.SettleWait(t.Context(), runID, approved, to, f.clock.now().Add(-time.Hour)); err != nil {
		t.Fatalf("settle: %v", err)
	}

	// When getting G-1
	got := reviewerSilentOfG1(t, f)

	// Then it names no silent reviewer
	if got != "" {
		t.Errorf("reviewerSilent = %q, want none", got)
	}
}
