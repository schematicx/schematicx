package run_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// requiresNothing makes the exit to end of f's implement station require no conditions.
func requiresNothing(f fixture) {
	f.runner.Definition.Current().Factories[0].Stations[0].Next.Requires = map[string]*definition.Requires{"": {}}
}

func TestMergePR_MergesAPRNoReviewLookedAtWhenItsExitRequiresNothingAndTheRepoNeedsNoReview(t *testing.T) {
	t.Parallel()

	// Given a repo with review: none, the work item's open PR #5 at abc that no review looked at, and an exit to end
	// with requires: {}
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")
	requiresNothing(f)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then GitHub got one squash merge pinned to abc
	if answer.IsError {
		t.Errorf("answer = %+v, want a merge", answer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestMergePR_HoldsForAPersonsApprovalWhenItsExitRequiresNothingAndTheRepoNeedsApproval(t *testing.T) {
	t.Parallel()

	// Given a repo with review: person_approval, no approval of PR #5, and an exit to end with requires: {}
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	requiresNothing(f)

	// When the agent calls merge_pr and ends its turn
	answer := mergeRunOnce(t, f)

	// Then it is held for a person's approval with nothing merged
	if answer.Content[0].Text != approvalHold {
		t.Errorf("answer = %+v, want %q", answer, approvalHold)
	}
	if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
		t.Errorf("G-1 waits for %q, want %q", d.WaitFor, run.WaitPersonApproval)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

// movedHeadMerge is a repo with review: none and PR #5 at head abc, whose review passed on old1, at a station whose
// exit to end requires the three conditions, with alice trusted.
func movedHeadMerge(t *testing.T) (fixture, *mergeGitHub) {
	t.Helper()
	gh := &mergeGitHub{pull: mergePull(branch, "open", false), files: map[string]string{"main": mergesWithoutReview}}
	f := mergePRFixture(t, gh, "acme/widgets")
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice"})
	reviewedAt(t, f, "old1")
	return f, gh
}

func TestMergePR_MergesAHeadPushedAfterThePassedReviewPinnedToThatHead(t *testing.T) {
	t.Parallel()

	// Given PR #5 at head abc, its review passed on old1, no open threads and no checks
	f, gh := movedHeadMerge(t)

	// When the agent calls merge_pr
	answer := callMergePR(t, f, 5, "{}")

	// Then GitHub got one squash merge pinned to abc
	if answer.IsError {
		t.Errorf("answer = %+v, want a merge", answer)
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": "abc"}}, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestMergePR_RefusesAHeadPushedAfterThePassedReviewNamingTheUnmetCondition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setUp func(gh *mergeGitHub)
		want  string
	}{
		{
			name:  "an open thread",
			setUp: func(gh *mergeGitHub) { gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?"))) },
			want: "a trusted reviewer left review threads to answer on pull request #5: made.txt:1 by alice; it " +
				"cannot merge. Do not work around this.",
		},
		{
			name:  "a failed check",
			setUp: func(gh *mergeGitHub) { gh.checkRuns = [][]map[string]any{{checkRun("test", "completed", "failure")}} },
			want:  "the check test failed on pull request #5's head abc; it cannot merge. Do not work around this.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given PR #5 at head abc, its review passed on old1, and the case's unmet condition
			f, gh := movedHeadMerge(t)
			tt.setUp(gh)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused naming the condition, and no merge was asked of GitHub
			if !answer.IsError || answer.Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if asked := gh.mergesAsked(); len(asked) != 0 {
				t.Errorf("merges asked = %v, want none", asked)
			}
		})
	}
}

func TestMergePR_RefusesWhenGitHubCannotBeReadForTheExitsConditions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		setUp  func(gh *mergeGitHub)
		prefix string
	}{
		{
			name: "threads", setUp: func(gh *mergeGitHub) { gh.threadsDown = true },
			prefix: "merge_pr could not read the review threads of pull request #5: ",
		},
		{
			name: "checks", setUp: func(gh *mergeGitHub) { gh.checksDown = true },
			prefix: "merge_pr could not read the checks on pull request #5: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given PR #5 at head abc, its review passed on old1, and GitHub failing the case's read
			f, gh := movedHeadMerge(t)
			tt.setUp(gh)

			// When the agent calls merge_pr
			answer := callMergePR(t, f, 5, "{}")

			// Then it is refused saying what could not be read, and no merge was asked of GitHub
			if !answer.IsError || !strings.HasPrefix(answer.Text, tt.prefix) {
				t.Errorf("answer = %+v, want an error starting %q", answer, tt.prefix)
			}
			if asked := gh.mergesAsked(); len(asked) != 0 {
				t.Errorf("merges asked = %v, want none", asked)
			}
		})
	}
}
