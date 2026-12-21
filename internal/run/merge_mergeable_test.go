package run_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// mergeableFixture is a fixture whose work item's open PR #5 was reviewed at its head abc in a repo the factory may
// merge without approval, with gh's PR read again every millisecond for up to limit while its mergeability is unknown.
func mergeableFixture(t *testing.T, gh *mergeGitHub, limit time.Duration) fixture {
	t.Helper()
	gh.pull = mergePull(branch, "open", false)
	gh.files = map[string]string{"main": mergesWithoutReview}
	f := mergePRFixture(t, gh, "acme/widgets")
	f.runner.MergeablePollInterval = time.Millisecond
	f.runner.MergeableWaitLimit = limit
	reviewedAt(t, f, "abc")
	return f
}

func TestMergePR_MergesAPRWhoseMergeabilityGitHubReportsOnALaterRead(t *testing.T) {
	// Given a PR GitHub reports as unknown on the first two reads and as mergeable on the next
	gh := &mergeGitHub{unknownReads: 2}
	f := mergeableFixture(t, gh, time.Minute)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the PR merged pinned to abc
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError || answer.Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestMergePR_RefusesAPRWhoseMergeabilityGitHubNeverReports(t *testing.T) {
	// Given a PR GitHub reports as unknown on every read
	gh := &mergeGitHub{unknownReads: 1 << 30}
	f := mergeableFixture(t, gh, 20*time.Millisecond)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused, saying GitHub never reported whether it can merge, and nothing merged
	want := "pull request #5 cannot be merged now: GitHub never reported whether it can merge, though merge_pr " +
		"asked again for a while; call merge_pr again later. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if merges := gh.mergesAsked(); len(merges) != 0 {
		t.Errorf("merges asked = %v, want none", merges)
	}
}

func TestMergePR_LeavesTheMergeToAPersonBeforeWaitingForAnUnknownMergeability(t *testing.T) {
	// Given a repo missing from may_merge whose PR reads unknown first and fails with 500 on any later read
	gh := &mergeGitHub{
		pull: mergePull(branch, "open", false), files: map[string]string{"main": factoryMerges},
		unknownReads: 1 << 30, pullFailsAfter: 1,
	}
	f := mergePRFixture(t, gh)
	f.runner.MergeablePollInterval = time.Millisecond

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the answer says a person merges, as may_merge decides before mergeability
	want := "Not merged: the server's may_merge does not list acme/widgets, so a person merges pull request #5 on " +
		"GitHub. Do not call merge_pr again. Call finish with a summary that asks the person to merge PR #5."
	if answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
}

func TestMergePR_RefusesAPRWhoseHeadMovedWhileItWaitedForTheMergeability(t *testing.T) {
	// Given a PR at head abc that reads unknown first and, on later reads, mergeable at a new head def
	gh := &mergeGitHub{unknownReads: 1, later: map[string]any{"head": map[string]any{"sha": "def", "ref": branch}}}
	f := mergeableFixture(t, gh, time.Minute)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused as changed while it waited, and nothing merged
	want := "pull request #5 changed while merge_pr waited for GitHub (abc, now def); call merge_pr again. Do not " +
		"work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if merges := gh.mergesAsked(); len(merges) != 0 {
		t.Errorf("merges asked = %v, want none", merges)
	}
}

func TestMergePR_AnswersAsMergedAPRMergedWhileItWaitedForTheMergeability(t *testing.T) {
	// Given a PR that reads open and unknown first and, on later reads, merged at the same head
	gh := &mergeGitHub{unknownReads: 1, later: map[string]any{"state": "closed", "merged_at": "2026-12-01T10:00:00Z"}}
	f := mergeableFixture(t, gh, time.Minute)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the answer is the already-merged one, and merge_pr asked no merge
	if answer.IsError || answer.Text != "Pull request #5 is already merged. Now call finish." {
		t.Errorf("answer = %+v, want the already-merged answer", answer)
	}
	if merges := gh.mergesAsked(); len(merges) != 0 {
		t.Errorf("merges asked = %v, want none", merges)
	}
}
