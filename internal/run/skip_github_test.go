package run_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// skippingOnGitHub makes f's factory build → review → after → end, review skipped on to after when when holds, with
// G-1 at build, its PR #5 at head abc on gh when withPR, and coderabbit an outside reviewer.
func skippingOnGitHub(t *testing.T, f fixture, when definition.Requires, gh *mergeGitHub, withPR bool) {
	t.Helper()
	review := station("review", to("after"))
	review.Skip = &definition.Skip{When: &when, To: "after"}
	withStations(t, f, station("build", to("review")), review, station("after", to(run.End)))
	if withPR {
		setPR(t, f, 5)
	}
	f.runner.Pulls = githubClient(t, gh)
	f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.runner.Trust = github.NewTrust("factory-bot", []string{coderabbitLogin})
}

// ranReview is G-1's runs when review ran after build.
var ranReview = []visit{
	{Station: "build", Number: 1, Status: run.Done, Next: "review"},
	{Station: "review", Number: 1, Status: run.Done, Next: "after"},
	{Station: "after", Number: 1, Status: run.Done, Next: run.End},
}

// skippedReview is G-1's runs when review was skipped after build.
var skippedReview = []visit{
	{Station: "build", Number: 1, Status: run.Done, Next: "review"},
	{Station: "after", Number: 1, Status: run.Done, Next: run.End},
}

func TestFinish_RunsAStationSkippedOnGitHubConditionsWhenGitHubCannotSayTheyHold(t *testing.T) {
	t.Parallel()

	open := mergePull(branch, "open", false)
	tests := []struct {
		name   string
		when   definition.Requires
		gh     *mergeGitHub
		withPR bool
		login  string
	}{
		{"the PR cannot be read", definition.Requires{ChecksPassed: true}, &mergeGitHub{}, true, "factory-bot"},
		{"the checks cannot be read", definition.Requires{ChecksPassed: true}, &mergeGitHub{
			pull: open, checksDown: true,
		}, true, "factory-bot"},
		{"the checks are still running", definition.Requires{ChecksPassed: true}, &mergeGitHub{
			pull: open, checkRuns: [][]map[string]any{{checkRun("build", "in_progress", "")}},
		}, true, "factory-bot"},
		{"the work item has no pull request", definition.Requires{ChecksPassed: true}, &mergeGitHub{
			pull: open,
		}, false, "factory-bot"},
		{"the outside reviewer has not reviewed", definition.Requires{Approved: []string{"coderabbit"}}, &mergeGitHub{
			pull: open,
		}, true, "factory-bot"},
		{"the reviews cannot be read", definition.Requires{Approved: []string{"coderabbit"}}, &mergeGitHub{
			pull: open, reviewsDown: true,
		}, true, "factory-bot"},
		{"the token's own login is unknown", definition.Requires{ThreadsAnswered: true}, &mergeGitHub{
			pull: open,
		}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose next station review is skipped on the case's GitHub condition, which GitHub
			// does not show to hold, and agents that finish
			f := newFixture(t, "")
			skippingOnGitHub(t, f, tt.when, tt.gh, tt.withPR)
			f.runner.Trust = github.NewTrust(tt.login, []string{coderabbitLogin})
			starts := scriptedClaude(t, f.runner, "finish_ok", "finish_ok", "finish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then an agent ran at review after build, and the build run holds no skipped entry
			if diff := cmp.Diff(ranReview, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"build", "review", "after"}, starts()); diff != "" {
				t.Errorf("agents started at (-want +got):\n%s", diff)
			}
			if got := skippedStations(t, f, runsOfG1(t, f)[0].ID); len(got) != 0 {
				t.Errorf("skipped entries of the build run = %v, want none", got)
			}
		})
	}
}

func TestFinish_SkipsAStationOnGitHubConditionsThatHold(t *testing.T) {
	t.Parallel()

	open := mergePull(branch, "open", false)
	tests := []struct {
		name string
		when definition.Requires
		gh   *mergeGitHub
	}{
		{"the checks all passed", definition.Requires{ChecksPassed: true}, &mergeGitHub{
			pull: open, checkRuns: [][]map[string]any{{checkRun("build", "completed", "success")}},
		}},
		{"the outside reviewer approved the head", definition.Requires{Approved: []string{"coderabbit"}}, &mergeGitHub{
			pull: open, reviews: []map[string]any{ghReview(coderabbitLogin, "APPROVED", "abc")},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose next station review is skipped on the case's GitHub condition, which holds
			// on GitHub, and agents that finish
			f := newFixture(t, "")
			skippingOnGitHub(t, f, tt.when, tt.gh, true)
			starts := scriptedClaude(t, f.runner, "finish_ok", "finish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then no agent ran at review, and the build run holds a skipped entry naming it
			if diff := cmp.Diff(skippedReview, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"build", "after"}, starts()); diff != "" {
				t.Errorf("agents started at (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"review"}, skippedStations(t, f, runsOfG1(t, f)[0].ID)); diff != "" {
				t.Errorf("skipped entries of the build run (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFinish_SkipsAStationOnAPersonsApprovalOnlyWhenItIsOfTheHead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		commit string
		want   []visit
	}{
		{"alice approved an earlier commit", "old", ranReview},
		{"alice approved the head", "abc", skippedReview},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at build, whose next station review is skipped when person approved, alice's approval of the
			// case's commit on PR #5 at head abc, and agents that finish
			f := newFixture(t, "")
			gh := &mergeGitHub{
				pull: mergePull(branch, "open", false), reviews: []map[string]any{ghReview("alice", "APPROVED", tt.commit)},
			}
			skippingOnGitHub(t, f, definition.Requires{Approved: []string{definition.PersonApprover}}, gh, true)
			f.runner.Trust = github.NewTrust("factory-bot", []string{"alice", coderabbitLogin})
			scriptedClaude(t, f.runner, "finish_ok", "finish_ok", "finish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then review ran on the earlier commit's approval and was skipped on the head's
			if diff := cmp.Diff(tt.want, visitsOf(t, f, 1)); diff != "" {
				t.Errorf("runs (-want +got):\n%s", diff)
			}
		})
	}
}
