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
