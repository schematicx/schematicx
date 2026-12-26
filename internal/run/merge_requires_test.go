package run_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
)

// withoutConditions gives the exit to end of f's implement station requires: {}.
func withoutConditions(f fixture) {
	f.runner.Definition.Current().Factories[0].Stations[0].Next.Requires = map[string]*definition.Requires{"": {}}
}

func TestMergePR_RefusesWhenTheMergeStationsExitHasNoRequires(t *testing.T) {
	t.Parallel()

	// Given a repo the factory merges without a review, and implement's exit to end with requires left out
	f, gh := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	withoutExitConditions(f)

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused naming the missing requires, and nothing merged
	want := "the exit of station implement that merge_pr judges has no requires, so nothing is merged: state its " +
		"conditions, requires: {} for none. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_RefusesWhenTheMergeStationHasNoExitToJudge(t *testing.T) {
	t.Parallel()

	// Given a repo the factory merges without a review, and implement leading to build or verify, neither of them end
	f, gh := mergeApprovalFixture(t, mergesWithoutReview, nil, "")
	f.runner.Definition.Current().Factories[0].Stations[0].Next = definition.Next{
		Outcomes: map[string]string{"again": "build", "merged": "verify"},
		Requires: map[string]*definition.Requires{"again": {}, "merged": {}},
	}

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then it is refused saying it needs an exit to judge, and nothing merged
	want := "station implement: a merge station needs an exit to end, or a single exit, whose conditions merge_pr " +
		"checks, so nothing is merged. Do not work around this."
	if !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want the error %q", answer, want)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestMergePR_CountsNoOutsideReviewersApprovalAsAPersons(t *testing.T) {
	t.Parallel()

	// Given a repo that needs a person's approval, coderabbit an outside reviewer whose login is trusted, and only
	// coderabbit's approval of the head abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice", coderabbitLogin})
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then G-1 is held for a person's approval, and nothing merged
	if answer.IsError || answer.Content[0].Text != approvalHold {
		t.Errorf("answer = %+v, want %q", answer, approvalHold)
	}
	if asked := gh.mergesAsked(); len(asked) != 0 {
		t.Errorf("merges asked = %v, want none", asked)
	}
}

func TestCheckWaits_KeepsAnApprovalHoldWhenOnlyAnOutsideReviewerApproves(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for a person's approval, coderabbit an outside reviewer whose login is trusted, and
	// then coderabbit's approval of the head abc
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	f.runner.OutsideReviewers = map[string]string{"coderabbit": coderabbitLogin}
	f.runner.Trust = github.NewTrust("factory-bot", []string{"alice", coderabbitLogin})
	mergeRunOnce(t, f)
	gh.setReviews(ghReview(coderabbitLogin, "APPROVED", "abc"))

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 still waits for person_approval
	if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
		t.Errorf("G-1 waits for %q, want %s", d.WaitFor, run.WaitPersonApproval)
	}
}

func TestMergePR_MergesAnApprovedPRWithAnOpenThreadWhenItsExitDoesNotRequireAnsweredThreads(t *testing.T) {
	t.Parallel()

	// Given a repo that needs a person's approval, requires: {} on the exit to end, alice's approval of the head abc,
	// and her open thread on made.txt:1
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	withoutConditions(f)
	gh.setReviews(ghReview("alice", "APPROVED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))

	// When the agent calls merge_pr
	answer := mergeRunOnce(t, f)

	// Then PR #5 is merged pinned to abc
	if answer.IsError {
		t.Errorf("answer = %+v, want the merge", answer)
	}
	want := []map[string]string{{"merge_method": "squash", "sha": "abc"}}
	if diff := cmp.Diff(want, gh.mergesAsked()); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
}

func TestCheckWaits_KeepsAnApprovalHoldOnAnOpenThreadWhenTheExitDoesNotRequireAnsweredThreads(t *testing.T) {
	t.Parallel()

	// Given G-1 held at implement for a person's approval with requires: {} on the exit to end, and alice then
	// posting a COMMENTED review with an open thread
	f, gh := mergeApprovalFixture(t, mergesAfterApproval, nil, "")
	withoutConditions(f)
	mergeRunOnce(t, f)
	gh.setReviews(ghReview("alice", "COMMENTED", "abc"))
	gh.setThreads(threadsAnswer(false, ghComment("alice", "Why this name?")))

	// When the runner checks the waits
	checkWaits(t, f.runner)

	// Then G-1 still waits for person_approval
	if d := detail(t, f.store); d.WaitFor != run.WaitPersonApproval {
		t.Errorf("G-1 waits for %q, want %s", d.WaitFor, run.WaitPersonApproval)
	}
}
