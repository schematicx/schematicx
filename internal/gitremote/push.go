// Package gitremote runs the git calls on a clone that reach its origin and so need a key: pushing a work item's
// branch and fetching from origin.
package gitremote

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// Git reaches a clone's origin with the git program and the key it is set up with.
type Git struct{}

// NotWorkItemBranchError is a push refused before anything was sent because Branch is not the work item Ref's own.
type NotWorkItemBranchError struct {
	Ref    string
	Branch string
}

func (e *NotWorkItemBranchError) Error() string {
	return fmt.Sprintf("%s is not the branch of %s, so it is not pushed", e.Branch, e.Ref)
}

// PushError is a push origin rejected; Output is git's trimmed message.
type PushError struct {
	Branch string
	Output string
}

func (e *PushError) Error() string { return "git push was rejected: " + e.Output }

// UpstreamError is a push origin accepted, so the commit is on origin, whose upstream setting failed afterwards.
type UpstreamError struct {
	Branch string
	Output string
}

func (e *UpstreamError) Error() string { return "push " + e.Branch + ": set its upstream: " + e.Output }

// Push pushes commit, which the checkout's branch must be at, to origin's branch of the same name and sets that as
// the branch's upstream. The branch must be the work item ref's own. checkout is a clone or one of its worktrees, and
// git and its hooks run there. It never forces, so origin rejects a push that is not a fast-forward. Hooks see the
// commit, not the branch, as the local ref. When only the upstream setting fails, the error is an *UpstreamError.
func (Git) Push(ctx context.Context, checkout, ref, branch, commit string) error {
	if !factory.IsWorkItemBranch(branch, ref) {
		return &NotWorkItemBranchError{Ref: ref, Branch: branch}
	}
	head := "refs/heads/" + branch
	out, err := worktree.Git(ctx, checkout, "rev-parse", "--verify", "--quiet", head+"^{commit}")
	if err != nil {
		return fmt.Errorf("push %s: read the branch: %s", branch, commandoutput.FirstLine(out, err))
	}
	if at := strings.TrimSpace(out); at != commit {
		return fmt.Errorf("push %s: the branch is at %s, not at %s", branch, at, commit)
	}
	// The commit, not the branch, so a commit made after the check above is not sent unchecked.
	out, err = worktree.Git(ctx, checkout, "push", "origin", commit+":"+head)
	if err != nil {
		return &PushError{Branch: branch, Output: strings.TrimSpace(out)}
	}
	// Config, not --set-upstream-to: origin/<branch> is missing when the fetch mapping skips it.
	for _, kv := range [][2]string{{"remote", "origin"}, {"merge", head}} {
		if out, err := worktree.Git(ctx, checkout, "config", "branch."+branch+"."+kv[0], kv[1]); err != nil {
			return &UpstreamError{Branch: branch, Output: commandoutput.FirstLine(out, err)}
		}
	}
	return nil
}

// Fetch runs git fetch --quiet origin with refspecs in the clone, within limit when it is positive, and returns git's
// output.
func (Git) Fetch(ctx context.Context, clone string, limit time.Duration, refspecs ...string) (string, error) {
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	return worktree.Git(ctx, clone, append([]string{"fetch", "--quiet", "origin"}, refspecs...)...)
}
