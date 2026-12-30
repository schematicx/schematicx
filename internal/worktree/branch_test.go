package worktree

import (
	"os/exec"
	"testing"
)

func TestFindBranch_DoesNotTakeTheBranchOfARefThatSharesItsStart(t *testing.T) {
	t.Parallel()

	// Given a clone whose only work item branch is G-12's
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"branch", "schematicx/G-12-other-work"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone}, args...)...).
			CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// When finding G-1's branch and G-12's
	g1, err1 := FindBranch(t.Context(), clone, "G-1")
	g12, err12 := FindBranch(t.Context(), clone, "G-12")

	// Then G-1 has none and G-12 has its own
	if err1 != nil || g1 != "" {
		t.Errorf("FindBranch(G-1) = %q, %v; want none", g1, err1)
	}
	if err12 != nil || g12 != "schematicx/G-12-other-work" {
		t.Errorf("FindBranch(G-12) = %q, %v; want schematicx/G-12-other-work", g12, err12)
	}
}

func TestFindBranch_SkipsTheBranchesOfSpawnedAgents(t *testing.T) {
	t.Parallel()

	// Given a clone with G-1's branch and, sorting before it, branches of its spawned implement and review agents
	clone := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"branch", "schematicx/G-1-spawn-implement-1"},
		{"branch", "schematicx/G-1-spawn-code-review-12"},
		{"branch", "schematicx/G-1-the-button"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone}, args...)...).
			CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// When finding G-1's branch
	got, err := FindBranch(t.Context(), clone, "G-1")

	// Then it is the work item's own branch
	if err != nil || got != "schematicx/G-1-the-button" {
		t.Errorf("FindBranch(G-1) = %q, %v; want schematicx/G-1-the-button", got, err)
	}
}

func TestOnBranchWithPrefix_AnswersFalseWithoutAnErrorForADetachedHead(t *testing.T) {
	t.Parallel()

	// Given a clone whose HEAD is detached
	clone := cloneWithCommit(t)
	if out, err := Git(t.Context(), clone, "checkout", "--quiet", "--detach"); err != nil {
		t.Fatalf("detach: %v\n%s", err, out)
	}

	// When reading it for a branch with G-1's prefix
	on, err := OnBranchWithPrefix(t.Context(), clone, "schematicx/G-1-")

	// Then it is not on one, and no error is returned
	if on || err != nil {
		t.Errorf("OnBranchWithPrefix = %v, %v; want false, nil", on, err)
	}
}

func TestOnBranchWithPrefix_AnswersFalseWithoutAnErrorForAMissingWorktree(t *testing.T) {
	t.Parallel()

	// Given a path where no worktree is
	missing := t.TempDir() + "/gone"

	// When reading it for a branch with G-1's prefix
	on, err := OnBranchWithPrefix(t.Context(), missing, "schematicx/G-1-")

	// Then it is not on one, and no error is returned
	if on || err != nil {
		t.Errorf("OnBranchWithPrefix = %v, %v; want false, nil", on, err)
	}
}
