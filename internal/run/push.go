package run

import (
	"context"
	"fmt"
	"strings"
)

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the worktree's branch cannot be pushed for a PR into base, or "" when it can: HEAD must be on
// branch, the tree clean, and branch ahead of origin/<base>.
func pushChecks(ctx context.Context, worktree, branch, base string) string {
	head, err := git(ctx, worktree, "symbolic-ref", "HEAD")
	if err != nil {
		return "the worktree's HEAD is not on a branch: check out " + branch + " again"
	}
	if strings.TrimSpace(head) != "refs/heads/"+branch {
		return fmt.Sprintf("the worktree is on %s, not on the work item's branch %s: check out %s again",
			strings.TrimPrefix(strings.TrimSpace(head), "refs/heads/"), branch, branch)
	}
	status, err := git(ctx, worktree, "status", "--porcelain")
	if err != nil {
		return "could not read the worktree's status: " + firstLine(status, err)
	}
	if strings.TrimSpace(status) != "" {
		return "the worktree has uncommitted changes: commit or remove them first"
	}
	count, err := git(ctx, worktree, "rev-list", "--count", "origin/"+base+"..HEAD")
	if err != nil {
		return "could not count the commits beyond origin/" + base + ": " + firstLine(count, err)
	}
	if strings.TrimSpace(count) == "0" {
		return fmt.Sprintf("%s has no commits beyond origin/%s: commit your work first", branch, base)
	}
	return ""
}

// push pushes branch from worktree to origin after pushChecks, never forcing, and answers why it did not, or "".
func push(ctx context.Context, worktree, branch, base string) string {
	if refusal := pushChecks(ctx, worktree, branch, base); refusal != "" {
		return refusal
	}
	ref := "refs/heads/" + branch
	out, err := git(ctx, worktree, "push", "--set-upstream", "origin", ref+":"+ref)
	if err != nil {
		return "git push was rejected: " + strings.TrimSpace(out)
	}
	return ""
}
