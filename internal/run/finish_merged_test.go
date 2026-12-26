package run_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
)

// mergedWithout is G-1 at implement, the merge station, whose exit to end requires requires, with coderabbit an
// outside reviewer, its PR #5 merged by a person, and issue #7 to close out with an open sub-issue #8.
func mergedWithout(t *testing.T, requires definition.Requires) (fixture, *subIssuesGitHub, *fakeLabeler) {
	t.Helper()
	f, pulls := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Next.Requires = map[string]*definition.Requires{
		"": &requires,
	}
	f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	pulls.setPull(mergePull(branch, "closed", true))
	gh, labels := withCloseOut(t, f)
	return f, gh, labels
}

func TestFinish_EndsAWorkItemWhosePRAPersonMergedWithoutTheApprovalItsExitRequires(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		approver string
	}{
		{name: "outside reviewer", approver: "coderabbit"},
		{name: "identity", approver: "altair"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at the merge station, whose exit to end requires the case's approval, which was never given,
			// and PR #5 merged
			f, gh, labels := mergedWithout(t, definition.Requires{Approved: []string{tt.approver}})
			out := filepath.Join(t.TempDir(), "finish.json")

			// When the agent finishes toward end
			runMergeStation(t, f, finishInto(out))

			// Then finish is accepted, G-1 ended and its issue was closed out
			if answer := readToolAnswer(t, out); answer.IsError {
				t.Errorf("answer = %+v, want finish accepted", answer)
			}
			assertDoneAtEnd(t, f)
			assertClosedOut(t, gh, labels)
		})
	}
}

func TestFinish_DoesNotReadTheReviewsOfAPRItKnowsIsMerged(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires coderabbit's approval on GitHub, and its PR #5 merged
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	githubRequiring(t, f, definition.Requires{Approved: []string{"coderabbit"}}, gh)
	f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	gh.setPull(mergePull(branch, "closed", true))

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is accepted without asking GitHub for PR #5's reviews
	if answer.IsError {
		t.Errorf("answer = %+v, want accepted", answer)
	}
	for _, r := range gh.recorded() {
		if strings.HasPrefix(r, "GET /repos/acme/widgets/pulls/5/reviews?") {
			t.Errorf("requests = %v, want no read of PR #5's reviews", gh.recorded())
			break
		}
	}
}

func TestFinish_MovesOnFromAStationThatIsNotTheMergeStationWhenItsPRIsMergedThoughAnApprovalIsMissing(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done leads to verify and requires altair's approval, which it never gave, and its PR
	// #5 merged
	f := newFixture(t, "")
	withStations(t, f,
		station("check", definition.Next{
			Outcomes: map[string]string{"done": "verify", "other": "build"},
			Requires: map[string]*definition.Requires{"done": {Approved: []string{"altair"}}},
		}),
		station("verify", to(run.End)),
		station("build", to(run.End)),
	)
	setPR(t, f, 5)
	f.runner.Pulls = githubClient(t, &mergeGitHub{pull: mergePull(branch, "closed", true)})

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is accepted and G-1 moved to verify
	if answer.IsError {
		t.Errorf("answer = %+v, want accepted", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "verify" {
		t.Errorf("G-1 at %q, want verify", d.Item.Station)
	}
}

// altairRefusal is finish's refusal at check while altair has not approved.
const altairRefusal = "cannot leave Check through the outcome `done` yet, as conditions it requires are not met:\n" +
	"- altair has not approved\nThe other outcomes of check are:\n- `other`: the ticket goes to **Build**."

// coderabbitHold is finish's answer at check while coderabbit has not approved PR #5 on GitHub.
const coderabbitHold = "approvals on GitHub are missing:\n- coderabbit has not approved pull request #5 on GitHub\n" +
	"The run is over and the work item waits until they have all approved or one requests changes, then this " +
	"station's agent runs again: end your turn without another tool call"

func TestFinish_RefusesOrHoldsAsBeforeWhileThePRIsNotMerged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		state    string
		approved string
		want     string
		waitFor  string
	}{
		{name: "open, identity missing", state: "open", approved: "altair", want: altairRefusal},
		{name: "closed unmerged, identity missing", state: "closed", approved: "altair", want: altairRefusal},
		{
			name: "open, outside reviewer missing", state: "open", approved: "coderabbit", want: coderabbitHold,
			waitFor: run.WaitGitHubApprovals,
		},
		{
			name: "closed unmerged, outside reviewer missing", state: "closed", approved: "coderabbit",
			want: coderabbitHold, waitFor: run.WaitGitHubApprovals,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at check, whose done requires the case's approval, which is missing, and its PR #5 in the
			// case's state and not merged
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			githubRequiring(t, f, definition.Requires{Approved: []string{tt.approved}}, gh)
			f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
			gh.setPull(mergePull(branch, tt.state, false))

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then finish is refused or held with the same answer as before merged PRs counted
			if !answer.IsError || answer.Content[0].Text != tt.want {
				t.Errorf("answer = %+v, want the error %q", answer, tt.want)
			}
			if d := detail(t, f.store); d.WaitFor != tt.waitFor {
				t.Errorf("G-1 waits for %q, want %q", d.WaitFor, tt.waitFor)
			}
		})
	}
}

func TestFinish_RefusesWithoutHoldingWhenThePRsMergedStateCannotBeReadWhileAConditionIsUnmet(t *testing.T) {
	t.Parallel()

	// Given G-1 at check, whose done requires altair's approval, which it never gave, and PR #5 unreadable on GitHub
	f := newFixture(t, "")
	gh := &mergeGitHub{}
	githubRequiring(t, f, definition.Requires{Approved: []string{"altair"}}, gh)
	gh.setPull(nil)

	// When G-1's agent finishes with done
	answer := finishDoneOnce(t, f)

	// Then finish is refused with a line saying why PR #5 could not be read, and G-1 stays at check, not held
	text := answer.Content[0].Text
	if !answer.IsError || !strings.Contains(text, "- altair has not approved") ||
		!strings.Contains(text, "- pull request #5 could not be read from GitHub (") ||
		!strings.Contains(text, "Not Found") {
		t.Errorf("answer = %+v, want isError naming altair and why pull request #5 could not be read", answer)
	}
	if d := detail(t, f.store); d.Item.Station != "check" || d.WaitFor != "" {
		t.Errorf("G-1 at %q waiting for %q, want at check, not waiting", d.Item.Station, d.WaitFor)
	}
}

func TestFinish_ReadsThePRNoMoreOftenWhenEveryConditionHolds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		approved string
		reads    int
	}{
		{name: "identity approved", approved: "altair", reads: 0},
		{name: "outside reviewer approved", approved: "coderabbit", reads: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given G-1 at check, whose done requires the case's approval, which is given, and its PR #5 open
			f := newFixture(t, "")
			gh := &mergeGitHub{}
			githubRequiring(t, f, definition.Requires{Approved: []string{tt.approved}}, gh)
			f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
			keepReviews(t, f, keptReview{"altair", "approve", "abc"})
			gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))

			// When G-1's agent finishes with done
			answer := finishDoneOnce(t, f)

			// Then finish is accepted, having read PR #5 as often as before merged PRs counted
			if answer.IsError {
				t.Errorf("answer = %+v, want accepted", answer)
			}
			if diff := cmp.Diff(tt.reads, pullReads(gh)); diff != "" {
				t.Errorf("reads of PR #5 (-want +got):\n%s", diff)
			}
		})
	}
}

// pullReads is how often gh was asked for PR #5 itself.
func pullReads(gh *mergeGitHub) int {
	n := 0
	for _, r := range gh.recorded() {
		if strings.HasPrefix(r, "GET /repos/acme/widgets/pulls/5?") {
			n++
		}
	}
	return n
}
