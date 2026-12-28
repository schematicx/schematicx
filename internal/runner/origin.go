package runner

import (
	"context"
	"fmt"
	"time"
)

// PathRemote reaches origin from a folder: a clone, or for Push one of its worktrees.
type PathRemote interface {
	Push(ctx context.Context, checkout, ref, branch, commit string) error
	Fetch(ctx context.Context, clone string, limit time.Duration, refspecs ...string) (string, error)
	DefaultBranch(ctx context.Context, clone string) (string, error)
}

// RepoRemote is Remote asked by repo name, the folders found in Work: a push goes from the work item's own worktree.
type RepoRemote struct {
	Work   *Work
	Remote PathRemote
}

// Push pushes commit from the work item ref's own worktree to origin as branch, as Remote's Push does.
func (r RepoRemote) Push(ctx context.Context, repo, ref, branch, commit string) error {
	if _, err := r.clone(repo); err != nil {
		return err
	}
	return r.Remote.Push(ctx, r.Work.WorktreePath(ref), ref, branch, commit)
}

// Fetch runs git fetch from origin with refspecs in repo's clone, as Remote's Fetch does.
func (r RepoRemote) Fetch(ctx context.Context, repo string, limit time.Duration, refspecs ...string) (string, error) {
	clone, err := r.clone(repo)
	if err != nil {
		return "", err
	}
	return r.Remote.Fetch(ctx, clone, limit, refspecs...)
}

// DefaultBranch is the name of the branch origin's HEAD points at for repo.
func (r RepoRemote) DefaultBranch(ctx context.Context, repo string) (string, error) {
	clone, err := r.clone(repo)
	if err != nil {
		return "", err
	}
	return r.Remote.DefaultBranch(ctx, clone)
}

func (r RepoRemote) clone(repo string) (string, error) {
	clone, ok := r.Work.ClonePath(repo)
	if !ok {
		return "", fmt.Errorf("no clone of %s is in the config", repo)
	}
	return clone, nil
}
