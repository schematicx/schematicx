package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// Remote reaches a repo's origin, which needs a key, by the repo's owner/repo; runner.RepoRemote on gitremote.Git is
// one.
type Remote interface {
	// Push pushes commit, which the branch of the work item ref's own worktree must be at, to origin as ref's branch
	// and sets its upstream, never forcing; git and its hooks run in that worktree. It refuses a branch that is not
	// ref's own before sending anything with a *factory.NotWorkItemBranchError, a rejected push's error is a
	// *factory.PushError, and a sent one whose upstream could not be set gives a *factory.UpstreamError.
	Push(ctx context.Context, repo, ref, branch, commit string) error
	// Fetch runs git fetch from origin with refspecs in repo's clone, within limit when it is positive, and returns
	// git's output.
	Fetch(ctx context.Context, repo string, limit time.Duration, refspecs ...string) (string, error)
	// DefaultBranch is the name of the branch origin's HEAD points at.
	DefaultBranch(ctx context.Context, repo string) (string, error)
}

// ErrNoRemote is the error of every call to origin by an Engine with no Remote.
var ErrNoRemote = errors.New("no remote is set, so origin cannot be reached")

// noRemote is the Remote of an Engine that has none: it reaches nothing and answers ErrNoRemote.
type noRemote struct{}

func (noRemote) Push(context.Context, string, string, string, string) error { return ErrNoRemote }

func (noRemote) Fetch(context.Context, string, time.Duration, ...string) (string, error) {
	return "", ErrNoRemote
}

func (noRemote) DefaultBranch(context.Context, string) (string, error) { return "", ErrNoRemote }

func (r *Engine) remote() Remote {
	if r.Remote != nil {
		return r.Remote
	}
	return noRemote{}
}

// Recreates BuildService.push and target of the old engine at 723c29a5.

// pushChecks is why the work item ref's main-line worktree's branch cannot be pushed for a PR into base, or "" when it
// can: HEAD must be on branch, the tree clean, and branch ahead of origin/<base>.
func pushChecks(ctx context.Context, f Work, ref, branch, base string) string {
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

// push pushes the target's branch from its worktree to origin after pushChecks, never forcing, and answers the commit
// it pushed, or why it did not.
func push(ctx context.Context, f Work, remote Remote, target prTarget) (commit, refusal string) {
	if refusal := pushChecks(ctx, f, target.ref, target.branch, target.base); refusal != "" {
		return "", refusal
	}
	commit, err := f.Head(ctx, target.ref, 0)
	if err != nil {
		return "", "could not read the worktree's HEAD: " + err.Error()
	}
	err = remote.Push(ctx, target.repo, target.ref, target.branch, commit)
	var rejected *factory.PushError
	var notOwn *factory.NotWorkItemBranchError
	var upstream *factory.UpstreamError
	switch {
	case err == nil, errors.As(err, &upstream):
		// Origin has the commit; a later push names its refspec, so a missing upstream blocks nothing.
		return commit, ""
	case errors.As(err, &rejected):
		return "", "git push was rejected: " + rejected.Output
	case errors.As(err, &notOwn):
		return "", fmt.Sprintf("%s is not the work item's own branch, so it is not pushed: check out the work item's "+
			"branch and delete %s", notOwn.Branch, notOwn.Branch)
	default:
		return "", "could not push " + target.branch + ": " + err.Error()
	}
}
