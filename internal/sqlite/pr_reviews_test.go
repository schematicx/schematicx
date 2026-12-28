package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestSetPullRequestReviews_KeepsTheReviewersForTheDetailAndTheList(t *testing.T) {
	// Given G-1 with a run whose work item has PR #12
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When recording an approval by bob and an open request of the app coderabbitai
	reviews := []factory.PullRequestReview{
		{
			Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved,
			Avatar: "https://avatars.example.com/b", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		},
		{Login: "coderabbitai[bot]", Name: "coderabbitai", Kind: factory.ReviewerApp, State: factory.ReviewRequested},
	}
	if _, err := s.SetPullRequestReviews(t.Context(), runID, reviews, false); err != nil {
		t.Fatalf("set PR reviews: %v", err)
	}

	// Then both G-1's detail and the work item list carry the two reviewers as recorded
	if diff := cmp.Diff(reviews, detail(t, s).PR.Reviews); diff != "" {
		t.Errorf("detail's reviews (-want +got):\n%s", diff)
	}
	items, err := s.ListWorkItemsWithRuns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].PR == nil {
		t.Fatalf("items = %+v, want G-1 with its PR", items)
	}
	if diff := cmp.Diff(reviews, items[0].PR.Reviews); diff != "" {
		t.Errorf("list's reviews (-want +got):\n%s", diff)
	}
}

func TestSetPullRequestReviews_IsNotFoundForAnUnknownRun(t *testing.T) {
	// Given a store without runs
	s := openRunStore(t)

	// When recording reviews for run 99
	_, err := s.SetPullRequestReviews(t.Context(), 99, nil, false)

	// Then it is ErrNotFound
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestSetPullRequestReviews_KeepsTheReviewersRecordedAtTheMerge(t *testing.T) {
	// Given G-1 with PR #12 whose reviewers were recorded at its merge as bob's approval
	s := openRunStore(t)
	runID, _, err := s.StartRun(t.Context(), "g", 1, admitted, newEntry(t, factory.KindIssue))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	atMerge := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved}}
	if _, err := s.SetPullRequestReviews(t.Context(), runID, atMerge, true); err != nil {
		t.Fatalf("set PR reviews at the merge: %v", err)
	}

	// When recording carol's request for changes after it
	later := []factory.PullRequestReview{atMerge[0], {
		Login: "carol", Name: "carol", Kind: factory.ReviewerPerson, State: factory.ReviewChangesRequested,
	}}
	stored, err := s.SetPullRequestReviews(t.Context(), runID, later, false)

	// Then nothing is stored and G-1's PR keeps bob's approval alone
	if err != nil || stored {
		t.Errorf("SetPullRequestReviews = %t, %v; want false, nil", stored, err)
	}
	if diff := cmp.Diff(atMerge, detail(t, s).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestSetPullRequestReviews_StoresNothingForAnEndedWorkItem(t *testing.T) {
	// Given G-1 ended after its failed run, with PR #12 and bob's request stored before the end
	s := openRunStore(t)
	runID := failedRun(t, s)
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	requested := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewRequested}}
	if _, err := s.SetPullRequestReviews(t.Context(), runID, requested, false); err != nil {
		t.Fatalf("set PR reviews: %v", err)
	}
	if _, _, _, err := s.EndWorkItem(t.Context(), "G", 1, newEntry(t, factory.KindDone),
		factory.Finish{Summary: "Ended.", Next: factory.End}, admitted, nil); err != nil {
		t.Fatalf("end G-1: %v", err)
	}

	// When recording bob's approval, as a read begun before the end would
	approved := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved}}
	stored, err := s.SetPullRequestReviews(t.Context(), runID, approved, false)

	// Then nothing is stored and G-1's PR keeps bob's request
	if err != nil || stored {
		t.Errorf("SetPullRequestReviews = %t, %v; want false, nil", stored, err)
	}
	if diff := cmp.Diff(requested, detail(t, s).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

// endedWithRequest is G-1 ended after its failed run, with PR #12 and bob's request stored before the end; it returns
// the run and the stored reviewers.
func endedWithRequest(t *testing.T, s *Store) (int64, []factory.PullRequestReview) {
	t.Helper()
	runID := failedRun(t, s)
	if err := s.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	requested := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewRequested}}
	if _, err := s.SetPullRequestReviews(t.Context(), runID, requested, false); err != nil {
		t.Fatalf("set PR reviews: %v", err)
	}
	if _, _, _, err := s.EndWorkItem(t.Context(), "G", 1, newEntry(t, factory.KindDone),
		factory.Finish{Summary: "Ended.", Next: factory.End}, admitted, nil); err != nil {
		t.Fatalf("end G-1: %v", err)
	}
	return runID, requested
}

func TestSetPullRequestReviews_StoresNothingForAnEndedWorkItemAlsoWhenGitHubReportsItsPRMerged(t *testing.T) {
	// Given G-1 ended with bob's request on PR #12
	s := openRunStore(t)
	runID, requested := endedWithRequest(t, s)

	// When recording bob's approval as final, as a poll that reads the PR merged after the end would
	approved := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved}}
	stored, err := s.SetPullRequestReviews(t.Context(), runID, approved, true)

	// Then nothing is stored and G-1's PR keeps bob's request
	if err != nil || stored {
		t.Errorf("SetPullRequestReviews = %t, %v; want false, nil", stored, err)
	}
	if diff := cmp.Diff(requested, detail(t, s).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}

func TestSetMergedPullRequestReviews_StoresTheReviewersAtTheFactorysMergeOfAnEndedWorkItem(t *testing.T) {
	// Given G-1 ended with bob's request on PR #12
	s := openRunStore(t)
	runID, _ := endedWithRequest(t, s)

	// When recording bob's approval as it stood at the merge the factory made
	approved := []factory.PullRequestReview{{Login: "bob", Name: "bob", Kind: factory.ReviewerPerson, State: factory.ReviewApproved}}
	stored, err := s.SetMergedPullRequestReviews(t.Context(), runID, approved)

	// Then it is stored and G-1's PR has bob's approval
	if err != nil || !stored {
		t.Errorf("SetMergedPullRequestReviews = %t, %v; want true, nil", stored, err)
	}
	if diff := cmp.Diff(approved, detail(t, s).PR.Reviews); diff != "" {
		t.Errorf("reviews (-want +got):\n%s", diff)
	}
}
