package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
)

// FindBranch returns the clone's branch with the work item ref's prefix that is not a spawn's, or "" when it has none.
func FindBranch(ctx context.Context, clone, ref string) (string, error) {
	// Not refname:short: git prints heads/<branch> for it when a tag shares the branch's name.
	out, err := Git(ctx, clone, "for-each-ref", "--format=%(refname)", "refs/heads/"+factory.BranchPrefix(ref)+"*")
	if err != nil {
		return "", fmt.Errorf("find branch of %s: %s", ref, commandoutput.FirstLine(out, err))
	}
	for line := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "refs/heads/"); ok &&
			strings.HasPrefix(name, factory.BranchPrefix(ref)) && !factory.IsSpawnSlug(strings.TrimPrefix(name, factory.BranchPrefix(ref))) {
			return name, nil
		}
	}
	return "", nil
}

// DefaultBranch is the name of the branch origin's HEAD points at.
func DefaultBranch(ctx context.Context, clone string) (string, error) {
	out, err := Git(ctx, clone, "ls-remote", "--symref", "origin", "HEAD")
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

// HasBranch reports whether branch exists in clone; its error means git could not tell.
func HasBranch(ctx context.Context, clone, branch string) (bool, error) {
	out, err := Git(ctx, clone, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(out) == "" {
		return false, nil
	}
	return false, err
}

// OnBranchWithPrefix reports whether worktree is there with a branch whose name starts with prefix checked out.
func OnBranchWithPrefix(ctx context.Context, worktree, prefix string) bool {
	if _, err := os.Stat(worktree); err != nil {
		return false
	}
	// Not --short: git prints heads/<branch> for it when a tag shares the branch's name.
	out, err := Git(ctx, worktree, "symbolic-ref", "HEAD")
	return err == nil && strings.HasPrefix(strings.TrimSpace(out), "refs/heads/"+prefix)
}
