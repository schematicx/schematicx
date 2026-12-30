package gateway

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
)

// Push pushes commit from repo's copy to GitHub's refs/heads/<branch>, never forced, so GitHub rejects a push that is
// not a fast-forward. The branch must be the work item ref's own; run runID's live grant must be for repo and branch
// and name open_pr or push_branch, else it is a *NotGrantedError, or a *factory.UnknownRunError for a run the gateway
// holds no grant or end of; and the commit must be the tip of a ref run runID handed in. Otherwise nothing is sent.
// Afterwards the copy's branch is at the commit. A rejected push is a *factory.PushError; GitHub not reached is an *UnreachableError.
func (g *Copies) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	if !factory.IsWorkItemBranch(branch, ref) {
		return &factory.NotWorkItemBranchError{Ref: ref, Branch: branch}
	}
	if g.grants.unknown(runID) {
		g.logger.Warn("gateway refused a push of an unknown run", "run", runID, "repo", repo, "branch", branch)
		return &factory.UnknownRunError{RunID: runID}
	}
	if missing := g.pushNotGranted(runID, repo, branch); missing != "" {
		g.logger.Warn("gateway refused a push", "run", runID, "repo", repo, "branch", branch, "missing", missing)
		return &NotGrantedError{Run: runID, Method: "push", Path: repo + " " + branch, Missing: missing}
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
	out, err := g.git(ctx, path, "", "for-each-ref", "--format=%(objectname) %(refname)", RunPlace(runID))
	if err != nil {
		return fmt.Errorf("push %s: read run %d's refs: %s", branch, runID, commandoutput.FirstLine(out, err))
	}
	handed := refsAt(out, commit)
	if len(handed) == 0 {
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
	for _, r := range handed {
		// The push is done, so a ref left behind costs only space, and DropRunRefs removes it at the next start.
		_, _ = g.git(ctx, path, "", "update-ref", "-d", r, commit)
	}
	return nil
}

// pushError tells a push GitHub refused from one that did not reach it; one that is neither is taken as refused.
func pushError(ctx context.Context, repo, branch, out string, err error) error {
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("push %s: %w", branch, ctx.Err())
	case errors.As(err, new(*keyError)):
		return reachError(ctx, repo, out, err)
	case strings.Contains(out, "[rejected]") || strings.Contains(out, "[remote rejected]"):
		return &factory.PushError{Branch: branch, Output: strings.TrimSpace(out)}
	case containsAny(out, noAccessSigns), containsAny(out, unreachableSigns):
		return reachError(ctx, repo, out, err)
	default:
		return &factory.PushError{Branch: branch, Output: strings.TrimSpace(out)}
	}
}

// refsAt is the refs of for-each-ref's "<object> <ref>" lines in out whose object is commit.
func refsAt(out, commit string) []string {
	var refs []string
	if commit == "" {
		return nil
	}
	for line := range strings.SplitSeq(out, "\n") {
		object, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok && object == commit {
			refs = append(refs, name)
		}
	}
	return refs
}

// pushNotGranted is what run runID's live grant misses to cover a push of branch to repo, "" when it covers it.
func (g *Copies) pushNotGranted(runID int64, repo, branch string) string {
	grant, ok := g.grants.live(runID)
	switch {
	case !ok:
		return "a live grant: the run has ended or was never granted"
	case !slices.Contains(grant.Tools, toolOpenPR) && !slices.Contains(grant.Tools, toolPushBranch):
		return "the tool " + toolOpenPR + " or " + toolPushBranch
	case !strings.EqualFold(grant.Repo, repo):
		return "the repo " + repo
	case grant.Branch == "" || grant.Branch != branch:
		return "the branch " + branch
	}
	return ""
}
