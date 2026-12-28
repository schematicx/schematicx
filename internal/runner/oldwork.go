package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/worktree"
)

// OldWorkError is work of a work item that an earlier version left where the runner never takes it from: a worktree
// under <Home>/worktrees with uncommitted changes, or a branch of the old clone with commits that are not on GitHub.
type OldWorkError struct {
	// Folder is the old worktree with uncommitted changes, or the old clone the branch is in.
	Folder string
	// Branch is the old clone's branch with commits that are not on GitHub, "" for a worktree.
	Branch string
}

func (e *OldWorkError) Error() string {
	if e.Branch == "" {
		return fmt.Sprintf("the old worktree %s has changes that are not committed: commit and push them first, then retry",
			e.Folder)
	}
	return fmt.Sprintf("the branch %s of %s has commits that are not on GitHub: push them first, then retry",
		e.Branch, e.Folder)
}

// oldWorktrees are the folders an earlier version checked the work item ref and its spawns out at.
func (f *Folders) oldWorktrees(ref string) []string {
	dirs := []string{filepath.Join(f.Home, "worktrees", ref)}
	spawns, _ := filepath.Glob(filepath.Join(f.Home, "worktrees", ref+"-spawn-*"))
	return append(dirs, spawns...)
}

// checkOldWork refuses, with an *OldWorkError, when an earlier version left work of ref that the runner's clone does not
// have: uncommitted changes in an old worktree, or a branch of ref or its spawns in the old clone with commits that are
// on no branch of origin, which is fetched once to tell. The old worktrees and the old clone are only read.
func (f *Folders) checkOldWork(ctx context.Context, clone string, c Clone, ref string) error {
	for _, dir := range f.oldWorktrees(ref) {
		if !worktree.Occupied(dir) {
			continue
		}
		out, err := worktree.Git(ctx, dir, "--no-optional-locks", "status", "--porcelain")
		if err == nil && strings.TrimSpace(out) != "" {
			return &OldWorkError{Folder: dir}
		}
	}
	if c.Path == "" {
		return nil
	}
	out, err := worktree.Git(ctx, c.Path, "for-each-ref", "--format=%(objectname) %(refname)",
		"refs/heads/"+factory.BranchPrefix(ref)+"*")
	if err != nil {
		return nil
	}
	fetched := false
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		commit, name, ok := strings.Cut(line, " refs/heads/")
		if !ok {
			continue
		}
		if onOrigin(ctx, clone, commit) {
			continue
		}
		if !fetched {
			fetched = true
			if out, err := f.lockedFetch(ctx, clone); err != nil {
				return fmt.Errorf("fetch to compare the old clone's branches with: %s", commandoutput.FirstLine(out, err))
			}
			if onOrigin(ctx, clone, commit) {
				continue
			}
		}
		return &OldWorkError{Folder: c.Path, Branch: name}
	}
	return nil
}

// onOrigin reports whether commit is in clone on a branch of origin.
func onOrigin(ctx context.Context, clone, commit string) bool {
	if _, err := worktree.Git(ctx, clone, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return false
	}
	out, err := worktree.Git(ctx, clone, "for-each-ref", "--count=1", "--contains", commit, "refs/remotes/origin/")
	return err == nil && strings.TrimSpace(out) != ""
}

func (f *Folders) lockedFetch(ctx context.Context, clone string) (string, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	return f.fetch()(ctx, clone, 0)
}

// HooksLeftBehind are the pre-push hooks of the old clones that the runner's clones do not run: one in the clone's
// .git/hooks, or in a core.hooksPath of its own outside the repo. A core.hooksPath inside the repo is carried over, and
// one of the person's global settings applies to the runner's clones too.
func (w *Work) HooksLeftBehind(ctx context.Context) []string {
	var hooks []string
	for _, c := range w.Clones {
		if hook := hookLeftBehind(ctx, c.Path); hook != "" {
			hooks = append(hooks, hook)
		}
	}
	return hooks
}

func hookLeftBehind(ctx context.Context, oldClone string) string {
	if oldClone == "" || repoHooksPath(ctx, oldClone) != "" {
		return ""
	}
	var dir string
	if out, err := worktree.Git(ctx, oldClone, "config", "--local", "--get", "core.hooksPath"); err == nil {
		dir = strings.TrimSpace(out)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(oldClone, dir)
		}
	} else if _, err := worktree.Git(ctx, oldClone, "config", "--get", "core.hooksPath"); err == nil {
		return ""
	} else {
		out, err := worktree.Git(ctx, oldClone, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return ""
		}
		dir = filepath.Join(strings.TrimSpace(out), "hooks")
	}
	hook := filepath.Join(dir, "pre-push")
	if info, err := os.Stat(hook); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return hook
}
