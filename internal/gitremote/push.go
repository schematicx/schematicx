// Package gitremote runs the git calls on a clone that reach its origin and so need a key: pushing a work item's
// branch or a factory edit's, fetching from origin and reading origin's branches.
package gitremote

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// Git reaches a clone's origin with the git program and the key it is set up with.
type Git struct{}

// Push pushes commit, which the checkout's branch must be at, to origin's branch of the same name and sets that as
// the branch's upstream. The branch must be the work item ref's own. checkout is a clone or one of its worktrees, and
// git and its hooks run there. It never forces, so origin rejects a push that is not a fast-forward. Hooks see the
// commit, not the branch, as the local ref. When only the upstream setting fails, the error is an *factory.UpstreamError.
func (Git) Push(ctx context.Context, checkout, ref, branch, commit string) error {
	if !factory.IsWorkItemBranch(branch, ref) {
		return &factory.NotWorkItemBranchError{Ref: ref, Branch: branch}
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
	out, err = push(ctx, checkout, "origin", commit+":"+head)
	if err != nil {
		return &factory.PushError{Branch: branch, Output: strings.TrimSpace(out)}
	}
	// Config, not --set-upstream-to: origin/<branch> is missing when the fetch mapping skips it.
	for _, kv := range [][2]string{{"remote", "origin"}, {"merge", head}} {
		if out, err := worktree.Git(ctx, checkout, "config", "branch."+branch+"."+kv[0], kv[1]); err != nil {
			return &factory.UpstreamError{Branch: branch, Output: commandoutput.FirstLine(out, err)}
		}
	}
	return nil
}

// Fetch runs git fetch --quiet origin with refspecs in the clone, within limit when it is positive, sending
// authorization, when it is set, as each request's Authorization header, and returns git's output.
func (Git) Fetch(ctx context.Context, clone, authorization string, limit time.Duration, refspecs ...string) (string,
	error,
) {
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	args := append([]string{"fetch", "--quiet", "origin"}, refspecs...)
	return worktree.GitWithKey(ctx, clone, worktree.OriginURL(ctx, clone), authorization, args...)
}

// DefaultBranch is the name of the branch origin's HEAD points at, read sending authorization as Fetch does.
func (Git) DefaultBranch(ctx context.Context, clone, authorization string) (string, error) {
	out, err := worktree.GitWithKey(ctx, clone, worktree.OriginURL(ctx, clone), authorization, "ls-remote", "--symref",
		"origin", "HEAD")
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(out, err))
	}
	for line := range strings.SplitSeq(out, "\n") {
		target, ok := strings.CutPrefix(line, "ref: refs/heads/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(target, "\t")
		return name, nil
	}
	return "", errors.New("origin has no HEAD branch")
}

// Heads runs git ls-remote --heads origin in the clone and returns git's output: a line per branch of origin, its
// commit and its ref.
func (Git) Heads(ctx context.Context, clone string) (string, error) {
	return worktree.Git(ctx, clone, "ls-remote", "--heads", "origin")
}

// PushNewBranch pushes the checkout's branch to origin's branch of the same name with --set-upstream, never forcing,
// and returns git's output. A push git refuses gives an error that wraps git's *exec.ExitError.
func (Git) PushNewBranch(ctx context.Context, checkout, branch string) (string, error) {
	ref := "refs/heads/" + branch
	return push(ctx, checkout, "--quiet", "--set-upstream", "origin", ref+":"+ref)
}

// push runs git push with args in checkout. Git exiting 0 is a push that went through, even when a hook's child kept
// the output open past the drain delay and the wait for it gave up.
func push(ctx context.Context, checkout string, args ...string) (string, error) {
	out, err := worktree.Git(ctx, checkout, append([]string{"push"}, args...)...)
	if errors.Is(err, exec.ErrWaitDelay) {
		return out, nil
	}
	return out, err
}
