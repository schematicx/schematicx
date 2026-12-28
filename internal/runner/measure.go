package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/worktree"
)

// GitMeasureLimit bounds each git call of measuring a PR's size: a stuck remote must not hold the clone's lock, which
// runs also wait on, for long.
const GitMeasureLimit = 60 * time.Second

// FindBranch is repo's clone's branch of the work item ref that is not a spawn's, or "" when it has none.
func (f *Folders) FindBranch(ctx context.Context, repo, ref string) (string, error) {
	clone, err := f.configuredClone(repo)
	if err != nil {
		return "", err
	}
	return worktree.FindBranch(ctx, clone, ref)
}

// WithCloneLock runs fn holding repo's clone's lock, so git calls fn makes in the clone see no other run's in between.
func (f *Folders) WithCloneLock(ctx context.Context, repo string, fn func() error) error {
	clone, err := f.configuredClone(repo)
	if err != nil {
		return err
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// OriginHead is the branch refs/remotes/origin/HEAD points at in repo's clone, without "origin/"; an error when it is
// not set.
func (f *Folders) OriginHead(ctx context.Context, repo string) (string, error) {
	out, err := f.measureGit(ctx, repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(out), "origin/"), nil
}

// FirstParentLog is the first-parent history of ref in repo's clone, newest first, one commit a line: its hash,
// committer date in RFC 3339 and subject, split by the unit separator \x1f.
func (f *Folders) FirstParentLog(ctx context.Context, repo, ref string) (string, error) {
	return f.measureGit(ctx, repo, "log", "--first-parent", "--format=%H%x1f%cI%x1f%s", ref)
}

// CommitDiff is commit's diff against its first parent in repo's clone, without context lines or whitespace changes,
// with renames found and paths unquoted.
func (f *Folders) CommitDiff(ctx context.Context, repo, commit string) (string, error) {
	return f.measureGit(ctx, repo, "-c", "core.quotePath=false", "diff", "-w", "-U0", "-M", "--no-color",
		"--no-ext-diff", "--no-textconv", commit+"^", commit)
}

func (f *Folders) measureGit(ctx context.Context, repo string, args ...string) (string, error) {
	clone, err := f.configuredClone(repo)
	if err != nil {
		return "", err
	}
	return worktree.GitStdout(ctx, clone, GitMeasureLimit, args...)
}

func (f *Folders) configuredClone(repo string) (string, error) {
	clone, ok := f.clone(repo)
	if !ok {
		return "", fmt.Errorf("no clone of %s is in the config", repo)
	}
	return clone, nil
}
