package run

import (
	"context"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/worktree"
)

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the work item ref's main-line worktree's branch cannot be pushed for a PR into base, or "" when it
// can: HEAD must be on branch, the tree clean, and branch ahead of origin/<base>.
func pushChecks(ctx context.Context, f folders, ref, branch, base string) string {
	head, err := f.CheckedOutRef(ctx, ref, 0)
	if err != nil {
		return "the worktree's HEAD is not on a branch: check out " + branch + " again"
	}
	if head != "refs/heads/"+branch {
		return fmt.Sprintf("the worktree is on %s, not on the work item's branch %s: check out %s again",
			strings.TrimPrefix(head, "refs/heads/"), branch, branch)
	}
	changed, err := f.HasChanges(ctx, ref, 0)
	if err != nil {
		return "could not read the worktree's status: " + err.Error()
	}
	if changed {
		return "the worktree has uncommitted changes: commit or remove them first"
	}
	count, err := f.CommitCount(ctx, ref, 0, "refs/remotes/origin/"+base+"..HEAD")
	if err != nil {
		return "could not count the commits beyond origin/" + base + ": " + err.Error()
	}
	if count == 0 {
		return fmt.Sprintf("%s has no commits beyond origin/%s: commit your work first", branch, base)
	}
	return ""
}

// push pushes branch from worktreeDir, the work item ref's main-line worktree, to origin after pushChecks, never
// forcing, and answers why it did not, or "".
func push(ctx context.Context, f folders, ref, worktreeDir, branch, base string) string {
	if refusal := pushChecks(ctx, f, ref, branch, base); refusal != "" {
		return refusal
	}
	head := "refs/heads/" + branch
	out, err := worktree.Git(ctx, worktreeDir, "push", "--set-upstream", "origin", head+":"+head)
	if err != nil {
		return "git push was rejected: " + strings.TrimSpace(out)
	}
	return ""
}
