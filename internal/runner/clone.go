package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/worktree"
)

// config is repo's entry in Clones, matched case-insensitively.
func (f *Folders) config(repo string) (Clone, bool) {
	for _, c := range f.Clones {
		if strings.EqualFold(c.Repo, repo) {
			return c, true
		}
	}
	return Clone{}, false
}

// ClonePath is the folder of the runner's own clone of repo, <Home>/clones/<owner>/<repo> with the names as Clones
// spells them, and whether repo is in Clones with an owner/repo name that makes one folder each.
func (f *Folders) ClonePath(repo string) (string, bool) {
	c, ok := f.config(repo)
	if !ok {
		return "", false
	}
	owner, name, ok := strings.Cut(c.Repo, "/")
	if !ok || !isFolderName(owner) || !isFolderName(name) {
		return "", false
	}
	return filepath.Join(f.Home, "clones", owner, name), true
}

func isFolderName(s string) bool {
	return filepath.IsLocal(s) && !strings.ContainsAny(s, `/\`)
}

// readyClone is the runner's clone of repo, made first with git clone from the repo's URL when it is not there, with
// origin set to the URL.
func (f *Folders) readyClone(ctx context.Context, repo string) (string, error) {
	c, ok := f.config(repo)
	dir, hasPath := f.ClonePath(repo)
	if !ok || !hasPath {
		return "", fmt.Errorf("%w %s", ErrNoClone, repo)
	}
	if isClone(dir) {
		return dir, pointOrigin(ctx, dir, c.URL)
	}
	unlock, err := worktree.LockClone(ctx, dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if isClone(dir) {
		return dir, setOrigin(ctx, dir, c.URL)
	}
	if err := makeClone(ctx, c, dir); err != nil {
		return "", fmt.Errorf("make the clone of %s: %w", c.Repo, err)
	}
	return dir, nil
}

// pointOrigin sets clone's origin to url when it names another, as the gateway's address changes with each start.
func pointOrigin(ctx context.Context, clone, url string) error {
	if url == "" || originURL(ctx, clone) == url {
		return nil
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return err
	}
	defer unlock()
	return setOrigin(ctx, clone, url)
}

// setOrigin is pointOrigin for a caller that holds clone's lock.
func setOrigin(ctx context.Context, clone, url string) error {
	if url == "" || originURL(ctx, clone) == url {
		return nil
	}
	if out, err := worktree.Git(ctx, clone, "remote", "set-url", "origin", url); err != nil {
		return fmt.Errorf("set the origin of %s: %s", clone, commandoutput.FirstLine(out, err))
	}
	return nil
}

func originURL(ctx context.Context, clone string) string {
	out, err := worktree.Git(ctx, clone, "config", "--get", "remote.origin.url")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func isClone(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.IsDir()
}

// makeClone clones c.URL at dir, with origin the URL, by way of a folder beside it, so a clone that failed halfway is
// never taken for one. Of the old clone's settings only a core.hooksPath inside the repo is carried over.
func makeClone(ctx context.Context, c Clone, dir string) error {
	if c.URL == "" {
		return errors.New("no URL to clone from is set")
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dir)+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	into := filepath.Join(tmp, "clone")
	if out, err := worktree.Git(ctx, tmp, "clone", "--quiet", "--", c.URL, into); err != nil {
		return errors.New(commandoutput.FirstLine(out, err))
	}
	if hooks := repoHooksPath(ctx, c.Path); hooks != "" {
		if out, err := worktree.Git(ctx, into, "config", "core.hooksPath", hooks); err != nil {
			return errors.New(commandoutput.FirstLine(out, err))
		}
	}
	return os.Rename(into, dir)
}

// repoHooksPath is the old clone's own core.hooksPath as a path inside the repo, or "" when it has none or it names a
// folder outside the repo, whose hooks are the person's and not the repo's.
func repoHooksPath(ctx context.Context, oldClone string) string {
	if oldClone == "" {
		return ""
	}
	out, err := worktree.Git(ctx, oldClone, "config", "--local", "--get", "core.hooksPath")
	if err != nil {
		return ""
	}
	hooks := strings.TrimSpace(out)
	if filepath.IsAbs(hooks) {
		rel, err := filepath.Rel(oldClone, hooks)
		if err != nil {
			return ""
		}
		hooks = rel
	}
	if !filepath.IsLocal(hooks) {
		return ""
	}
	return filepath.ToSlash(hooks)
}

// foreignWorktree reports whether dir is a linked worktree of a clone outside <Home>/clones, as an earlier version
// made in the old clone.
func (f *Folders) foreignWorktree(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".git")) //nolint:gosec // a worktree's .git file, under the engine's home
	if err != nil {
		return false
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return false
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	rel, err := filepath.Rel(resolvedPath(filepath.Join(f.Home, "clones")), resolvedPath(gitdir))
	return err != nil || !filepath.IsLocal(rel)
}

func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// bringOverBranch gives the runner's clone a branch an earlier run made, before it is checked out, under the clone's
// lock: from a worktree the old clone holds at worktreeDir, else from origin, else from the old clone. The old clone
// is only read.
func (f *Folders) bringOverBranch(ctx context.Context, clone string, c Clone, branch, worktreeDir string) (string, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	head := "refs/heads/" + branch
	if f.foreignWorktree(worktreeDir) {
		return worktree.Git(ctx, clone, "fetch", "--quiet", worktreeDir, head+":"+head)
	}
	if has, err := worktree.HasBranch(ctx, clone, branch); err != nil || has {
		return "", err
	}
	if out, err := f.fetch()(ctx, clone, 0); err != nil {
		return out, err
	}
	if _, err := worktree.Git(ctx, clone, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch); err == nil {
		return worktree.Git(ctx, clone, "branch", "--no-track", branch, "refs/remotes/origin/"+branch)
	}
	if c.Path == "" {
		return "", nil
	}
	if has, err := worktree.HasBranch(ctx, c.Path, branch); err == nil && has {
		return worktree.Git(ctx, clone, "fetch", "--quiet", c.Path, head+":"+head)
	}
	return "", nil
}

// fetchForeignHead brings the commits of a worktree the old clone holds at dir into the runner's clone, so its HEAD
// can be checked out there; a dir that is no such worktree is left alone.
func (f *Folders) fetchForeignHead(ctx context.Context, clone, dir string) error {
	if !f.foreignWorktree(dir) {
		return nil
	}
	if out, err := worktree.Git(ctx, clone, "fetch", "--quiet", dir, "HEAD"); err != nil {
		return errors.New(commandoutput.FirstLine(out, err))
	}
	return nil
}

// removeForeignWorktree removes a worktree the old clone holds at dir as a folder, leaving the old clone's record of
// it for git there to prune.
func (f *Folders) removeForeignWorktree(dir string) error {
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the old clone's worktree %s: %w", dir, err)
	}
	return nil
}
