package worktree

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// gitOut runs git in dir and answers its output without the trailing newline, failing the test on an error.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := Git(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(out)
}

func TestAdd_BranchesANewBranchFromOriginsBaseWhenALocalBranchIsNamedOriginBase(t *testing.T) {
	t.Parallel()

	// Given a clone whose origin/main is its first commit, and a local branch named origin/main at a later commit
	clone := cloneWithCommit(t)
	originMain := gitOut(t, clone, "rev-parse", "HEAD")
	gitOut(t, clone, "update-ref", "refs/remotes/origin/main", originMain)
	gitOut(t, clone, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty",
		"-m", "local")
	gitOut(t, clone, "branch", "origin/main")

	// When a first visit adds its worktree on a new branch from origin's default branch main
	dir := filepath.Join(t.TempDir(), "G-1")
	noFetch := func(context.Context, string) (string, error) { return "", nil }
	main := func(context.Context, string) (string, error) { return "main", nil }
	if out, err := Add(t.Context(), clone, "schematicx/G-1-label", dir, false, noFetch, main); err != nil {
		t.Fatalf("Add: %v\n%s", err, out)
	}

	// Then the worktree starts at origin's main, not at the local branch's commit
	if got := gitOut(t, dir, "rev-parse", "HEAD"); got != originMain {
		t.Errorf("worktree HEAD = %s, want origin/main's %s", got, originMain)
	}
}
