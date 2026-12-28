package run_test

import (
	"strings"
	"testing"
)

func TestPushBranch_RefusesABranchThatIsNotTheWorkItemsOwnAndSendsNothingToOrigin(t *testing.T) {
	t.Parallel()

	// Given an open PR, and a branch named G-1's bare prefix, which is no work item's own but sorts first among G-1's
	const notOwn = "schematicx/G-1-"
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	before := gitIn(t, originOf(t, f.clone), "for-each-ref", "--format=%(refname) %(objectname)")

	// When the agent checks that branch out, commits on it and calls push_branch
	answer := pushBranchRun(t, f, "git checkout -q -b "+notOwn+" && "+commitScript("/dev/null"), "{}")

	// Then the answer refuses the branch as not the work item's own, and origin's refs are unchanged
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, notOwn+" is not the work item's own branch") {
		t.Errorf("answer = %+v, want a refusal naming %s as not the work item's own branch", answer, notOwn)
	}
	if after := gitIn(t, originOf(t, f.clone), "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
		t.Errorf("origin's refs = %q, want them unchanged at %q", after, before)
	}
}
