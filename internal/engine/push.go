package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
	// OriginDefaultBranch is the name of the branch origin's HEAD points at.
	OriginDefaultBranch(ctx context.Context, repo string) (string, error)
	// GrantRun lets run grant.RunID reach what grant names until EndRun or grant.Until, and answers the Authorization
	// header's value that lets the run fetch from the gateway and hand commits over while its grant lasts.
	GrantRun(ctx context.Context, grant factory.RunGrant) (string, error)
	// RenewRun grants as GrantRun does when the gateway holds no grant of grant.RunID and knows of no end of it, keeps a
	// grant it holds, and fails for a run whose grant ended, in one step at the gateway; it answers as GrantRun does.
	RenewRun(ctx context.Context, grant factory.RunGrant) (string, error)
	// EndRun ends run runID's grant, so its key reaches nothing more and nothing more is done in its name.
	EndRun(ctx context.Context, runID int64) error
	// EndAllRuns ends every run's grant the gateway holds but those of the runs keep.
	EndAllRuns(ctx context.Context, keep []int64) error
	// GrantRead lets a key fetch repo, and nothing else, until EndRead with the answered id or until lifetime has passed
	// on the gateway's clock, and answers the id and the Authorization header's value of the key. The gateway holds it in
	// memory only.
	GrantRead(ctx context.Context, repo string, lifetime time.Duration) (id, authorization string, err error)
	// EndRead ends the read grant id, so its key fetches nothing more; ending one the gateway does not hold is no error.
	EndRead(ctx context.Context, id string) error
}

// ErrNoRemote is the error of every call to origin by an Engine with no Remote.
var ErrNoRemote = errors.New("no remote is set, so origin cannot be reached")

// noRemote is the Remote of an Engine that has none: it reaches nothing and answers ErrNoRemote.
type noRemote struct{}

func (noRemote) Push(context.Context, string, int64, string, string, string) error {
	return ErrNoRemote
}

func (noRemote) OriginDefaultBranch(context.Context, string) (string, error) { return "", ErrNoRemote }

func (noRemote) GrantRun(context.Context, factory.RunGrant) (string, error) { return "", nil }

func (noRemote) RenewRun(context.Context, factory.RunGrant) (string, error) { return "", nil }

func (noRemote) EndRun(context.Context, int64) error { return nil }

func (noRemote) EndAllRuns(context.Context, []int64) error { return nil }

func (noRemote) GrantRead(context.Context, string, time.Duration) (string, string, error) {
	return "", "", nil
}

func (noRemote) EndRead(context.Context, string) error { return nil }

func (r *Engine) remote() Remote {
	if r.Remote != nil {
		return r.Remote
	}
	return noRemote{}
}

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the target's main-line worktree's branch cannot be pushed for a PR into its base, or "" when it
// can: HEAD must be on the branch, the tree clean, and the branch ahead of origin/<base>. It answers what it read.
func (r *Engine) pushChecks(ctx context.Context, target prTarget) (runner.PushFacts, string) {
	facts, err := r.pushFacts(ctx, target)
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

// pushFacts reads what a push of the target's branch depends on in its main-line worktree.
func (r *Engine) pushFacts(ctx context.Context, target prTarget) (runner.PushFacts, error) {
	answer, err := r.act(ctx, target.ref, target.runID, runner.ActionRequest{
		Kind: runner.ActionPushFacts, Push: target.pushRequest(),
	})
	return answer.PushFacts, failed(answer, err)
}

// failed is err, or else the error of an action's answer that names a failure.
func failed(answer runner.ActionAnswer, err error) error {
	if err == nil && answer.Failure != "" {
		return errors.New(answer.Failure)
	}
	return err
}

// unknownPush is the refusal of a push whose hand-over or recording was asked for but not answered. The push is not
// asked again by itself: calling the tool again reads the worktree afresh and pushes, or finds the branch pushed.
func unknownPush(branch string) string {
	return "the push of " + branch + " was asked for, but its outcome is unknown: it may or may not have been " +
		"handed over. Call the tool again to push the branch, or to see that it is already pushed"
}

// push hands the target's branch's commit over to the gateway from its worktree after pushChecks, running the repo's
// pre-push hook there, then has the gateway push it to origin, never forcing; it answers the commit it pushed, or why
// it did not. A hand-over the gateway refuses as an unknown run is asked once more after regrant.
func (r *Engine) push(ctx context.Context, target prTarget) (commit, refusal string) {
	facts, refusal := r.pushChecks(ctx, target)
	if refusal != "" {
		return "", refusal
	}
	if facts.HeadError != "" {
		return "", "could not read the worktree's HEAD: " + facts.HeadError
	}
	commit = facts.Head
	remote := r.remote()
	handOver := runner.ActionRequest{
		Kind: runner.ActionHandOver, HandOver: runner.HandOverRequest{
			Repo: target.repo, Ref: target.ref, RunID: target.runID, Branch: target.branch, Commit: commit,
			Authorization: r.runAuthorization(target.runID),
		},
	}
	answer, err := r.act(ctx, target.ref, target.runID, handOver)
	if err == nil && answer.UnknownRun && r.regrant(target.runID)(ctx) == nil {
		answer, err = r.act(ctx, target.ref, target.runID, handOver)
	}
	if errors.Is(err, ErrOutcomeUnknown) {
		return "", unknownPush(target.branch)
	}
	if err := failed(answer, err); err != nil {
		return "", "could not push " + target.branch + ": " + err.Error()
	}
	if answer.HandedOver.Refused {
		return "", "git push was rejected: " + answer.HandedOver.Output
	}
	err = remote.Push(ctx, target.repo, target.runID, target.ref, target.branch, commit)
	var rejected *factory.PushError
	var notOwn *factory.NotWorkItemBranchError
	var notRun *factory.NotRunCommitError
	var unreachable *factory.UnreachableError
	var noAccess *factory.NoAccessError
	switch {
	case err == nil:
		return r.recordPush(ctx, target, commit)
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
	case outcomeUnknown(err):
		return "", "the push of " + target.branch + " to GitHub was asked for, but its outcome is unknown: it may " +
			"or may not have reached GitHub. Call the tool again to push the branch, or to see that it is already pushed"
	default:
		return "", "could not push " + target.branch + ": " + err.Error()
	}
}

// recordPush has the target's clone note that commit was pushed to origin as its branch, and answers push's answer.
func (r *Engine) recordPush(ctx context.Context, target prTarget, commit string) (string, string) {
	answer, err := r.act(ctx, target.ref, target.runID, runner.ActionRequest{
		Kind: runner.ActionPushed, Push: target.pushRequest(), Commit: commit,
	})
	if errors.Is(err, ErrOutcomeUnknown) {
		return "", fmt.Sprintf("pushed %s to %s, but recording it in the clone got no answer, so its outcome is "+
			"unknown: call the tool again to see that it is pushed", commit, target.branch)
	}
	if err := failed(answer, err); err != nil {
		return "", fmt.Sprintf("pushed %s to %s, but could not record it in the clone: %s", commit, target.branch,
			err.Error())
	}
	return commit, ""
}

func (t prTarget) pushRequest() runner.PushRequest {
	return runner.PushRequest{Repo: t.repo, Ref: t.ref, Branch: t.branch, Base: t.base}
}
