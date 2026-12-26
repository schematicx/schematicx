package run_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestRefreshIssue_TellsTheSubscribersThatTheWorkItemChangedWhenItsTitleChanged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose issue #7 now has a new title on GitHub, and a watch on every work item
	f := newFixture(t, "")
	f.runner.IssueReader = githubClient(t, &issueGitHub{title: "Label the save button", body: "The save button has no label."})
	changes := watchChanges(f.runner)

	// When refreshing G-1's issue
	changed, err := f.runner.RefreshIssue(t.Context(), "G", 1, nil)
	if err != nil {
		t.Fatalf("RefreshIssue: %v", err)
	}

	// Then G-1 was told as changed
	if !changed {
		t.Errorf("changed = false, want true")
	}
	if diff := cmp.Diff([]string{"G-1"}, changes()); diff != "" {
		t.Errorf("changed work items (-want +got):\n%s", diff)
	}
}

func TestRefreshIssue_PublishesNothingWhenTheIssueTextIsUnchanged(t *testing.T) {
	t.Parallel()

	// Given G-1 whose issue #7 on GitHub has the same title and body, and a watch on every work item
	f := newFixture(t, "")
	f.runner.IssueReader = githubClient(t, &issueGitHub{title: "Label the button", body: "The save button has no label."})
	changes := watchChanges(f.runner)

	// When refreshing G-1's issue
	changed, err := f.runner.RefreshIssue(t.Context(), "G", 1, nil)
	if err != nil {
		t.Fatalf("RefreshIssue: %v", err)
	}

	// Then nothing was told as changed
	if changed {
		t.Errorf("changed = true, want false")
	}
	if got := changes(); len(got) != 0 {
		t.Errorf("changed work items = %v, want none", got)
	}
}
