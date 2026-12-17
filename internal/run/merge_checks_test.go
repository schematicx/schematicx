package run_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

const mergedAnswer = "Merged pull request #5 by squash; its branch is kept. Now call finish."

func checkRun(name, status, conclusion string) map[string]any {
	run := map[string]any{"name": name, "status": status, "conclusion": nil}
	if conclusion != "" {
		run["conclusion"] = conclusion
	}
	return run
}

// checksFixture is a fixture whose work item's open PR #5 was reviewed at its head abc in a repo the factory may merge
// without approval, with gh's checks polled every millisecond for up to limit.
func checksFixture(t *testing.T, gh *mergeGitHub, limit time.Duration) fixture {
	t.Helper()
	gh.pull = mergePull(branch, "open", false)
	gh.files = map[string]string{"main": mergesWithoutReview}
	f := mergePRFixture(t, gh, "acme/widgets")
	f.runner.CheckPollInterval = time.Millisecond
	f.runner.CheckWaitLimit = limit
	reviewedAt(t, f, "abc")
	return f
}

func TestMergePR_WaitsForARunningCheckThenMergesOnceItSucceeds(t *testing.T) {
	// Given a check that runs on the first read of the head's checks and succeeded on the next
	gh := &mergeGitHub{checkRuns: [][]map[string]any{
		{checkRun("build", "in_progress", "")},
		{checkRun("build", "completed", "success")},
	}}
	f := checksFixture(t, gh, time.Minute)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then the checks were read again after the first, and the PR merged pinned to abc
	if reads := gh.checkRunReads(); reads < 2 {
		t.Errorf("check run reads = %d, want at least 2", reads)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if answer.IsError || answer.Text != mergedAnswer {
		t.Errorf("answer = %+v, want %q", answer, mergedAnswer)
	}
}

func TestMergePR_RefusesAHeadWithAFailedCheck(t *testing.T) {
	tests := []struct {
		name string
		gh   *mergeGitHub
		want string
	}{
		{
			name: "check run",
			gh: &mergeGitHub{checkRuns: [][]map[string]any{{
				checkRun("build", "completed", "success"), checkRun("test", "completed", "failure"),
			}}},
			want: "the check test failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
		{
			name: "commit status",
			gh: &mergeGitHub{statuses: []map[string]any{
				{"context": "ci/lint", "state": "success"}, {"context": "ci/deploy", "state": "error"},
			}},
			want: "the check ci/deploy failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the PR's head with the case's failed check
			f := checksFixture(t, tt.gh, time.Minute)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused naming the check, and no merge was asked of GitHub
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if len(tt.gh.mergesAsked()) != 0 {
				t.Errorf("merges asked = %v, want none", tt.gh.mergesAsked())
			}
		})
	}
}

func TestMergePR_RefusesWhenChecksAreStillRunningPastTheLimit(t *testing.T) {
	// Given a check run and a commit status that never finish, and a wait limit of 20 milliseconds
	gh := &mergeGitHub{
		checkRuns: [][]map[string]any{{checkRun("build", "queued", ""), checkRun("lint", "completed", "success")}},
		statuses:  []map[string]any{{"context": "ci/deploy", "state": "pending"}},
	}
	f := checksFixture(t, gh, 20*time.Millisecond)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then it is refused naming the running checks, and no merge was asked of GitHub
	want := "the checks on pull request #5 are still running (build, ci/deploy); call merge_pr again once they " +
		"finish. Do not work around this."
	if !answer.IsError || answer.Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if len(gh.mergesAsked()) != 0 {
		t.Errorf("merges asked = %v, want none", gh.mergesAsked())
	}
}

func TestMergePR_MergesAHeadWithNoChecksAtAll(t *testing.T) {
	// Given a head with no check runs and no commit statuses
	gh := &mergeGitHub{}
	f := checksFixture(t, gh, time.Minute)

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
