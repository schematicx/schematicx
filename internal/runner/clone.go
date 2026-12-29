package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
// origin set to the URL and the name and e-mail commits are made with set as the configured clone gives them now.
func (f *Folders) readyClone(ctx context.Context, repo, authorization string) (string, error) {
	c, ok := f.config(repo)
	dir, hasPath := f.ClonePath(repo)
	if !ok || !hasPath {
		return "", fmt.Errorf("%w %s", ErrNoClone, repo)
	}
	if isClone(dir) {
		return dir, refresh(ctx, dir, cloneSettings(ctx, c, dir))
	}
	unlock, err := worktree.LockClone(ctx, dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if isClone(dir) {
		return dir, setAll(ctx, dir, stale(ctx, dir, cloneSettings(ctx, c, dir)))
	}
	if err := makeClone(ctx, c, dir, authorization); err != nil {
		return "", fmt.Errorf("make the clone of %s: %w", c.Repo, err)
	}
	return dir, nil
}

// cloneSettings are what each use of the runner's clone of c sets: origin, as the gateway's address changes with each
// start, and the identity, which the person may set at c.Path after a run failed for want of one.
func cloneSettings(ctx context.Context, c Clone, clone string) [][2]string {
	settings := commitIdentity(ctx, c.Path, clone)
	if c.URL != "" {
		settings = append(settings, [2]string{"remote.origin.url", c.URL})
	}
	return settings
}

// refresh sets the settings clone's own config doesn't already hold, under the clone's lock.
func refresh(ctx context.Context, clone string, settings [][2]string) error {
	if len(stale(ctx, clone, settings)) == 0 {
		return nil
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return err
	}
	defer unlock()
	return setAll(ctx, clone, stale(ctx, clone, settings))
}

func stale(ctx context.Context, clone string, settings [][2]string) [][2]string {
	var differ [][2]string
	for _, setting := range settings {
		out, err := worktree.Git(ctx, clone, "config", "--local", "--get", setting[0])
		if setting[1] == "" && err == nil || setting[1] != "" && (err != nil || strings.TrimSpace(out) != setting[1]) {
			differ = append(differ, setting)
		}
	}
	return differ
}

// setAll sets each setting in clone's own config, and removes the ones whose value is "".
func setAll(ctx context.Context, clone string, settings [][2]string) error {
	for _, setting := range settings {
		args := []string{"config", "--local", setting[0], setting[1]}
		if setting[1] == "" {
			args = []string{"config", "--local", "--unset-all", setting[0]}
		}
		if out, err := worktree.Git(ctx, clone, args...); err != nil && (setting[1] != "" || exitCode(err) != 5) {
			return fmt.Errorf("set %s in %s: %s", setting[0], clone, commandoutput.FirstLine(out, err))
		}
	}
	return nil
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

func isClone(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.IsDir()
}

// makeClone clones c.URL at dir, with origin the URL, by way of a folder beside it, so a clone that failed halfway is
// never taken for one. Its fetches prune, so a branch deleted or renamed on GitHub is never taken for the work item's.
// Of the old clone's settings only a core.hooksPath inside the repo and the name and e-mail commits are made with are
// carried over.
func makeClone(ctx context.Context, c Clone, dir, authorization string) error {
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
	if out, err := worktree.GitWithKey(ctx, tmp, c.URL, authorization, "clone", "--quiet", "--", c.URL, into); err != nil {
		return errors.New(commandoutput.FirstLine(out, err))
	}
	settings := [][2]string{{"remote.origin.prune", "true"}}
	if hooks := repoHooksPath(ctx, c.Path); hooks != "" {
		settings = append(settings, [2]string{"core.hooksPath", hooks})
	}
	if err := setAll(ctx, into, append(settings, commitIdentity(ctx, c.Path, into)...)); err != nil {
		return err
	}
	return os.Rename(into, dir)
}

// commitIdentity is the user.name and user.email git commits with at the old clone, global includeIf sections that
// match its folder included, with "" for one git has none of, so a copy of a setting removed since is removed too. Its
// own config file's values win, read with git in dir, a folder that is there, so they also count when git refuses to
// read the old clone. A key git could not read at all is left out, so a failed read never removes a copy.
func commitIdentity(ctx context.Context, oldClone, dir string) [][2]string {
	if oldClone == "" {
		return nil
	}
	var identity [][2]string
	for _, key := range []string{"user.name", "user.email"} {
		value, _ := configValue(ctx, dir, "--includes", "--file", filepath.Join(oldClone, ".git", "config"), "--get", key)
		if value == "" {
			var err error
			if value, err = configValue(ctx, oldClone, "--get", key); err != nil {
				continue
			}
		}
		identity = append(identity, [2]string{key, value})
	}
	return identity
}

// configValue is the value git config gives with args in dir, "" when it has none, or an error when git failed.
func configValue(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := worktree.Git(ctx, dir, append([]string{"config"}, args...)...)
	if exitCode(err) == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// needIdentity fails, saying what to set, when git's settings name no user.name or user.email to commit with in dir,
// a folder of repo. git may guess them from the machine instead, but only on some machines.
func (f *Folders) needIdentity(ctx context.Context, repo, dir string) error {
	name, nameErr := worktree.Git(ctx, dir, "config", "--get", "user.name")
	email, emailErr := worktree.Git(ctx, dir, "config", "--get", "user.email")
	if nameErr == nil && emailErr == nil && strings.TrimSpace(name) != "" && strings.TrimSpace(email) != "" {
		return nil
	}
	where := ""
	if c, ok := f.config(repo); ok && c.Path != "" {
		where = ", or in " + c.Path
	}
	return fmt.Errorf("git has no name and e-mail to commit with: set user.name and user.email with git config "+
		"--global%s", where)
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

// branchFromOrigin gives the runner's clone a local branch an earlier run made from origin's, when it has none, under
// the clone's lock, so a work item open before the runner had its own clone goes on from its branch on GitHub.
func (f *Folders) branchFromOrigin(ctx context.Context, clone, branch, authorization string) (string, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	return f.originBranch(ctx, clone, branch, true, authorization)
}

// originBranch is branchFromOrigin for a caller that holds the clone's lock, fetching first, sending authorization,
// when the clone has no copy of origin's branch only when fetch is set.
func (f *Folders) originBranch(ctx context.Context, clone, branch string, fetch bool, authorization string) (string,
	error,
) {
	if has, err := worktree.HasBranch(ctx, clone, branch); err != nil || has {
		return "", err
	}
	remote := "refs/remotes/origin/" + branch
	if !hasRef(ctx, clone, remote) && fetch {
		if out, err := f.fetch()(ctx, clone, authorization, 0); err != nil {
			return out, err
		}
	}
	if !hasRef(ctx, clone, remote) {
		return "", nil
	}
	return worktree.Git(ctx, clone, "branch", "--no-track", branch, remote)
}

func hasRef(ctx context.Context, clone, ref string) bool {
	_, err := worktree.Git(ctx, clone, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}
