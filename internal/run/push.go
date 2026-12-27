package run

import (
	"context"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/worktree"
)

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the worktree's branch cannot be pushed for a PR into base, or "" when it can: HEAD must be on
// branch, the tree clean, and branch ahead of origin/<base>.
func pushChecks(ctx context.Context, worktreeDir, branch, base string) string {
	head, err := worktree.Git(ctx, worktreeDir, "symbolic-ref", "HEAD")
	if err != nil {
		return "the worktree's HEAD is not on a branch: check out " + branch + " again"
	}
	if strings.TrimSpace(head) != "refs/heads/"+branch {
		return fmt.Sprintf("the worktree is on %s, not on the work item's branch %s: check out %s again",
			strings.TrimPrefix(strings.TrimSpace(head), "refs/heads/"), branch, branch)
	}
	status, err := worktree.Git(ctx, worktreeDir, "status", "--porcelain")
	if err != nil {
		return "could not read the worktree's status: " + worktree.FirstLine(status, err)
	}
	if strings.TrimSpace(status) != "" {
		return "the worktree has uncommitted changes: commit or remove them first"
	}
	count, err := worktree.Git(ctx, worktreeDir, "rev-list", "--count", "origin/"+base+"..HEAD")
	if err != nil {
		return "could not count the commits beyond origin/" + base + ": " + worktree.FirstLine(count, err)
	}
	if strings.TrimSpace(count) == "0" {
		return fmt.Sprintf("%s has no commits beyond origin/%s: commit your work first", branch, base)
	}
	return ""
}

// push pushes branch from worktree to origin after pushChecks, never forcing, and answers why it did not, or "".
func push(ctx context.Context, worktreeDir, branch, base string) string {
	if refusal := pushChecks(ctx, worktreeDir, branch, base); refusal != "" {
		return refusal
	}
	ref := "refs/heads/" + branch
	out, err := worktree.Git(ctx, worktreeDir, "push", "--set-upstream", "origin", ref+":"+ref)
	if err != nil {
		return "git push was rejected: " + strings.TrimSpace(out)
	}
	return ""
}
