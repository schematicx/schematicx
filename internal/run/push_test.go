package run_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/run/fakeclaude"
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

func TestPushBranch_AnswersTheCommitItSentWhenTheBranchMovesDuringThePush(t *testing.T) {
	t.Parallel()

	// Given PR #5 open, and a pre-push hook that commits on the branch once, while the first push runs
	f := pushFixture(t, &pullsGitHub{pulls: []map[string]any{ghPull(5, "open", false)}})
	dir := t.TempDir()
	hooks, moved := filepath.Join(f.clone, ".git", "hooks"), filepath.Join(dir, "moved")
	fakeclaude.WriteExecutable(t, filepath.Join(hooks, "pre-push"), "#!/bin/sh\n[ -e '"+moved+"' ] || "+
		"{ touch '"+moved+"' && git -c user.name=t -c user.email=t commit -q --allow-empty -m moved; }\n")
	// A core.hooksPath in the user's global git config would otherwise bypass the clone's hooks.
	gitIn(t, f.clone, "config", "core.hooksPath", hooks)
	head, out := filepath.Join(dir, "head"), filepath.Join(dir, "answer")

	// When the agent commits and calls push_branch, in its first turn only, as the hook's commit makes it go on
	fakeClaudeStream(t, f.runner, "success.jsonl", "if [ ! -e '"+out+"' ]; then "+commitScript(head)+
		" && tool push_branch '{}' '"+out+"'; fi")
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the answer names the agent's commit, not the one the hook made after the push had begun
	commit := readFileTrimmed(t, head)
	if answer := readToolAnswer(t, out); answer.IsError || !strings.Contains(answer.Content[0].Text, "Pushed "+commit+" ") {
		t.Errorf("answer = %+v, want it to name the pushed commit %s", answer, commit)
	}
}
