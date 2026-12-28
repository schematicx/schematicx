package run

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/gitremote"
)

// Remote reaches a clone's origin, which needs a key; gitremote.Git is one.
type Remote interface {
	// Push pushes the clone's branch at commit to origin as the work item ref's branch and sets its upstream, never
	// forcing. It refuses a branch that is not ref's own before sending anything, and a rejected push's error is a
	// *gitremote.PushError.
	Push(ctx context.Context, clone, ref, branch, commit string) error
	// Fetch runs git fetch from origin with refspecs in the clone, within limit when it is positive, and returns git's
	// output.
	Fetch(ctx context.Context, clone string, limit time.Duration, refspecs ...string) (string, error)
}

func (r *Runner) remote() Remote {
	if r.Remote != nil {
		return r.Remote
	}
	return gitremote.Git{}
}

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

// push pushes branch of the work item ref from clone to origin after pushChecks on ref's main-line worktree, never
// forcing, and answers why it did not, or "".
func push(ctx context.Context, f folders, remote Remote, clone, ref, branch, base string) string {
	if refusal := pushChecks(ctx, f, ref, branch, base); refusal != "" {
		return refusal
	}
	commit, err := f.Head(ctx, ref, 0)
	if err != nil {
		return "could not read the worktree's HEAD: " + err.Error()
	}
	err = remote.Push(ctx, clone, ref, branch, commit)
	var rejected *gitremote.PushError
	var notOwn *gitremote.NotWorkItemBranchError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &rejected):
		return "git push was rejected: " + rejected.Output
	case errors.As(err, &notOwn):
		return fmt.Sprintf("%s is not the work item's own branch, so it is not pushed", notOwn.Branch)
	default:
		return "could not push " + branch + ": " + err.Error()
	}
}
