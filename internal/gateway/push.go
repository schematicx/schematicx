package gateway

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
)

// Push pushes commit from repo's copy to GitHub's refs/heads/<branch>, never forced, so GitHub rejects a push that is
// not a fast-forward. The branch must be the work item ref's own, and the commit the tip of a ref run runID handed in;
// otherwise nothing is sent. Afterwards the copy's branch is at the commit. A rejected push is a *factory.PushError;
// GitHub not reached is an *UnreachableError.
func (g *Gateway) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	if !factory.IsWorkItemBranch(branch, ref) {
		return &factory.NotWorkItemBranchError{Ref: ref, Branch: branch}
	}
	path, err := g.copyPath(repo)
	if err != nil {
		return err
	}
	place, err := g.place(repo)
	if err != nil {
		return err
	}
	unlock, err := g.lock(ctx, repo)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(path); err != nil {
		return &NotRunCommitError{RunID: runID, Commit: commit}
	}
	out, err := g.git(ctx, path, "", "for-each-ref", "--format=%(objectname)", RunPlace(runID))
	if err != nil {
		return fmt.Errorf("push %s: read run %d's refs: %s", branch, runID, commandoutput.FirstLine(out, err))
	}
	if !lineIn(out, commit) {
		return &NotRunCommitError{RunID: runID, Commit: commit}
	}
	head := "refs/heads/" + branch
	out, err = g.git(ctx, path, place, "push", "--no-verify", place, commit+":"+head)
	if err != nil {
		return pushError(ctx, repo, branch, out, err)
	}
	if out, err := g.git(ctx, path, "", "update-ref", head, commit); err != nil {
		return fmt.Errorf("push %s: move the copy's branch: %s", branch, commandoutput.FirstLine(out, err))
	}
	return nil
}

// pushError tells a push GitHub refused from one that did not reach it; one that is neither is taken as refused.
func pushError(ctx context.Context, repo, branch, out string, err error) error {
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("push %s: %w", branch, ctx.Err())
	case strings.Contains(out, "[rejected]") || strings.Contains(out, "[remote rejected]"):
		return &factory.PushError{Branch: branch, Output: strings.TrimSpace(out)}
	case containsAny(out, noAccessSigns), containsAny(out, unreachableSigns):
		return reachError(ctx, repo, out, err)
	default:
		return &factory.PushError{Branch: branch, Output: strings.TrimSpace(out)}
	}
}

func lineIn(out, want string) bool {
	if want == "" {
		return false
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
