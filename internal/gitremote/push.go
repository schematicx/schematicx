// Package gitremote runs the git calls on a clone that reach its origin and so need a key: pushing a work item's
// branch and fetching from origin.
package gitremote

import (
	"context"
	"fmt"
	"strings"
	"time"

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

// Push pushes the clone's branch, which must be the work item ref's own and point at commit, to origin's branch of the
// same name and sets it as the branch's upstream. It never forces, so origin rejects a push that is not a fast-forward.
func (Git) Push(ctx context.Context, clone, ref, branch, commit string) error {
	if !worktree.IsWorkItemBranch(branch, ref) {
		return &NotWorkItemBranchError{Ref: ref, Branch: branch}
	}
	head := "refs/heads/" + branch
	out, err := worktree.Git(ctx, clone, "rev-parse", "--verify", "--quiet", head+"^{commit}")
	if err != nil {
		return fmt.Errorf("push %s: read the branch: %s", branch, worktree.FirstLine(out, err))
	}
	if at := strings.TrimSpace(out); at != commit {
		return fmt.Errorf("push %s: the branch is at %s, not at %s", branch, at, commit)
	}
	// The local branch, not the bare commit, so --set-upstream sets branch.<branch>.remote and merge as agents expect.
	out, err = worktree.Git(ctx, clone, "push", "--set-upstream", "origin", head+":"+head)
	if err != nil {
		return &PushError{Branch: branch, Output: strings.TrimSpace(out)}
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
