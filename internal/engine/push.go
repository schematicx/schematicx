package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// Remote is the gateway: it reaches a repo's origin on GitHub, which needs a key, by the repo's owner/repo, and takes
// in the commits runs hand over to it.
type Remote interface {
	// Push pushes commit, which run runID must have handed over, to origin as ref's branch, never forcing. It refuses a
	// branch that is not ref's own with a *factory.NotWorkItemBranchError and a commit the run did not hand over with a
	// *factory.NotRunCommitError, before sending anything; a rejected push's error is a *factory.PushError, GitHub not
	// reached a *factory.UnreachableError and a key with no access to repo a *factory.NoAccessError.
	Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error
	// DefaultBranch is the name of the branch origin's HEAD points at.
	DefaultBranch(ctx context.Context, repo string) (string, error)
	// RunAuthorization is the Authorization header's value that lets run runID fetch from the gateway and hand commits
	// over, while its grant lasts.
	RunAuthorization(runID int64) string
	// RunAPIAuthorization is the Authorization header's value that lets the engine call the gateway's API in run runID's
	// name, within its grant; it never goes to the run's agent or its git.
	RunAPIAuthorization(runID int64) string
	// GrantRun lets run grant.RunID reach what grant names with its key until EndRun or grant.Until.
	GrantRun(ctx context.Context, grant factory.RunGrant) error
	// RenewRun grants as GrantRun does when the gateway holds no grant of grant.RunID and knows of no end of it, keeps a
	// grant it holds, and fails for a run whose grant ended, in one step at the gateway.
	RenewRun(ctx context.Context, grant factory.RunGrant) error
	// EndRun ends run runID's grant, so its key reaches nothing more.
	EndRun(ctx context.Context, runID int64) error
	// EndAllRuns ends every run's grant the gateway holds.
	EndAllRuns(ctx context.Context) error
}

// ErrNoRemote is the error of every call to origin by an Engine with no Remote.
var ErrNoRemote = errors.New("no remote is set, so origin cannot be reached")

// noRemote is the Remote of an Engine that has none: it reaches nothing and answers ErrNoRemote.
type noRemote struct{}

func (noRemote) Push(context.Context, string, int64, string, string, string) error {
	return ErrNoRemote
}

func (noRemote) DefaultBranch(context.Context, string) (string, error) { return "", ErrNoRemote }

func (noRemote) RunAuthorization(int64) string { return "" }

func (noRemote) RunAPIAuthorization(int64) string { return "" }

func (noRemote) GrantRun(context.Context, factory.RunGrant) error { return nil }

func (noRemote) RenewRun(context.Context, factory.RunGrant) error { return nil }

func (noRemote) EndRun(context.Context, int64) error { return nil }

func (noRemote) EndAllRuns(context.Context) error { return nil }

func (r *Engine) remote() Remote {
	if r.Remote != nil {
		return r.Remote
	}
	return noRemote{}
}

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the target's main-line worktree's branch cannot be pushed for a PR into its base, or "" when it
// can: HEAD must be on the branch, the tree clean, and the branch ahead of origin/<base>. It answers what it read.
func pushChecks(ctx context.Context, f Work, target prTarget) (runner.PushFacts, string) {
	facts, err := f.PushFacts(ctx, target.pushRequest())
	if err != nil {
		return facts, "could not read the worktree's status: " + err.Error()
	}
	branch, base := target.branch, target.base
	if facts.CheckedOutRefError != "" {
		return facts, "the worktree's HEAD is not on a branch: check out " + branch + " again"
	}
	if facts.CheckedOutRef != "refs/heads/"+branch {
		return facts, fmt.Sprintf("the worktree is on %s, not on the work item's branch %s: check out %s again",
			strings.TrimPrefix(facts.CheckedOutRef, "refs/heads/"), branch, branch)
	}
	if facts.ChangesError != "" {
		return facts, "could not read the worktree's status: " + facts.ChangesError
	}
	if facts.Changed {
		return facts, "the worktree has uncommitted changes: commit or remove them first"
	}
	if facts.AheadOfBaseError != "" {
		return facts, "could not count the commits beyond origin/" + base + ": " + facts.AheadOfBaseError
	}
	if facts.AheadOfBase == 0 {
		return facts, fmt.Sprintf("%s has no commits beyond origin/%s: commit your work first", branch, base)
	}
	return facts, ""
}

// push hands the target's branch's commit over to the gateway from its worktree after pushChecks, running the repo's
// pre-push hook there, then has the gateway push it to origin, never forcing; it answers the commit it pushed, or why
// it did not. A hand-over the gateway refuses with a *factory.UnknownRunError is tried once more after regrant.
func push(ctx context.Context, f Work, remote Remote, regrant func(context.Context) error, target prTarget,
) (commit, refusal string) {
	facts, refusal := pushChecks(ctx, f, target)
	if refusal != "" {
		return "", refusal
	}
	if facts.HeadError != "" {
		return "", "could not read the worktree's HEAD: " + facts.HeadError
	}
	commit = facts.Head
	req := runner.HandOverRequest{
		Repo: target.repo, Ref: target.ref, RunID: target.runID, Branch: target.branch, Commit: commit,
		Authorization: remote.RunAuthorization(target.runID),
	}
	handed, err := f.HandOver(ctx, req)
	if unknown := (*factory.UnknownRunError)(nil); errors.As(err, &unknown) && regrant(ctx) == nil {
		handed, err = f.HandOver(ctx, req)
	}
	if err != nil {
		return "", "could not push " + target.branch + ": " + err.Error()
	}
	if handed.Refused {
		return "", "git push was rejected: " + handed.Output
	}
	err = remote.Push(ctx, target.repo, target.runID, target.ref, target.branch, commit)
	var rejected *factory.PushError
	var notOwn *factory.NotWorkItemBranchError
	var notRun *factory.NotRunCommitError
	var unreachable *factory.UnreachableError
	var noAccess *factory.NoAccessError
	switch {
	case err == nil:
		if err := f.Pushed(ctx, target.pushRequest(), commit); err != nil {
			return "", fmt.Sprintf("pushed %s to %s, but could not record it in the clone: %s", commit,
				target.branch, err.Error())
		}
		return commit, ""
	case errors.As(err, &rejected):
		return "", "git push was rejected: " + rejected.Output
	case errors.As(err, &notOwn):
		return "", fmt.Sprintf("%s is not the work item's own branch, so it is not pushed: check out the work item's "+
			"branch and delete %s", notOwn.Branch, notOwn.Branch)
	case errors.As(err, &notRun):
		return "", fmt.Sprintf("%s was not handed over by this run, so it is not pushed", notRun.Commit)
	case errors.As(err, &unreachable):
		return "", fmt.Sprintf("could not push %s: GitHub cannot be reached for %s; try the push again later: %s",
			target.branch, unreachable.Repo, unreachable.Output)
	case errors.As(err, &noAccess):
		return "", fmt.Sprintf("could not push %s: the GitHub key has no access to %s, or it does not exist: %s",
			target.branch, noAccess.Repo, noAccess.Output)
	default:
		return "", "could not push " + target.branch + ": " + err.Error()
	}
}

func (t prTarget) pushRequest() runner.PushRequest {
	return runner.PushRequest{Repo: t.repo, Ref: t.ref, Branch: t.branch, Base: t.base}
}
