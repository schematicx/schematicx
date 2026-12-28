package engine

import (
	"testing"

	"github.com/schematicx/schematicx/internal/github"
)

func TestMergeBlocker_NamesAPRThatIsNotOpenByItsState(t *testing.T) {
	t.Parallel()

	// Given a closed PR that GitHub would otherwise merge
	mergeable := true
	pr := github.PullRequest{State: "closed", HeadSHA: "abc", Mergeable: &mergeable, MergeableState: "clean"}

	// When asking what stands in the way of merging it
	blocker := mergeBlocker(pr)

	// Then the reason names its state
	if want := "it is closed, not open"; blocker != want {
		t.Errorf("mergeBlocker = %q, want %q", blocker, want)
	}
}

func TestMergeBlocker_LetsAnOpenCleanPRWithAHeadMerge(t *testing.T) {
	t.Parallel()

	// Given an open, ready PR with no conflicts and a head commit
	mergeable := true
	pr := github.PullRequest{State: "open", HeadSHA: "abc", Mergeable: &mergeable, MergeableState: "clean"}

	// When asking what stands in the way of merging it
	blocker := mergeBlocker(pr)

	// Then nothing does
	if blocker != "" {
		t.Errorf("mergeBlocker = %q, want none", blocker)
	}
}
