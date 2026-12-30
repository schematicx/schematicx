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
	return findBranchUnder(ctx, clone, ref, "refs/heads/")
}

// FindOriginBranch is FindBranch among the clone's copies of origin's branches.
func FindOriginBranch(ctx context.Context, clone, ref string) (string, error) {
	return findBranchUnder(ctx, clone, ref, "refs/remotes/origin/")
}

func findBranchUnder(ctx context.Context, clone, ref, namespace string) (string, error) {
	// Not refname:short: git prints heads/<branch> for it when a tag shares the branch's name.
	out, err := Git(ctx, clone, "for-each-ref", "--format=%(refname)", namespace+factory.BranchPrefix(ref)+"*")
	if err != nil {
		return "", fmt.Errorf("find branch of %s: %s", ref, commandoutput.FirstLine(out, err))
	}
	for line := range strings.SplitSeq(out, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), namespace); ok &&
			strings.HasPrefix(name, factory.BranchPrefix(ref)) && !factory.IsSpawnSlug(strings.TrimPrefix(name, factory.BranchPrefix(ref))) {
			return name, nil
		}
	}
	return "", nil
}

// HasBranch reports whether branch exists in clone; its error means git could not tell.
func HasBranch(ctx context.Context, clone, branch string) (bool, error) {
	return HasRef(ctx, clone, "refs/heads/"+branch)
}

// HasRef reports whether the full ref name ref exists in clone; its error means git could not tell.
func HasRef(ctx context.Context, clone, ref string) (bool, error) {
	out, err := Git(ctx, clone, "rev-parse", "--verify", "--quiet", ref)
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
