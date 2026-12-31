package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/schematicx/schematicx/internal/process"
)

// openTmpRoot opens <home>/tmp as openHomeRoot does.
func openTmpRoot(home string) (*os.Root, error) { return openHomeRoot(home, "tmp") }

// openHomeRoot opens <home>/<name> as an os.Root, refusing it when it is a symbolic link or not a folder, so nothing
// outside home is listed, killed or removed through it. A missing <home>/<name> gives nil and no error.
func openHomeRoot(home, name string) (*os.Root, error) {
	tmpRoot := filepath.Join(home, name)
	info, err := os.Lstat(tmpRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder (mode %s)", tmpRoot, info.Mode().Type())
	}
	root, err := os.OpenRoot(tmpRoot)
	if err != nil {
		return nil, err
	}
	// OpenRoot follows a link, so a folder swapped for one after the Lstat is caught here.
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, fmt.Errorf("%s changed while it was opened", tmpRoot)
	}
	return root, nil
}

// Folders makes and removes the working folders of runs: their temporary folders under <Home>/tmp and their
// worktrees under <Home>/checkouts, of the runner's own clones under <Home>/clones.
type Folders struct {
	// Home is the engine's home folder; a run's temporary folder is <Home>/tmp/<run number>.
	Home string
	// Clones are the repos, in the config's order; the first whose Repo matches is used.
	Clones []Clone
	// Origin, when set, is the address a repo not in Clones is reached at with git, as <Origin>/git/<owner>/<repo>.git,
	// its clone's origin; unset, only Clones' repos are served.
	Origin string
	// WorktreeRemoveLimit bounds each git step of removing a worktree and the wait for its clone's lock; it must be
	// positive.
	WorktreeRemoveLimit time.Duration
	// Logger receives what could not be cleaned up; nil discards it.
	Logger *slog.Logger
	// RemoveTree removes a folder directly under <home>/tmp; nil means RemoveTmpDir.
	RemoveTree func(home, dir string) error
	// Fetch brings origin's branches into a clone before a new branch is made from origin's default branch, and the
	// default branch before measuring PRs; with nil, preparing a new branch fails with ErrNoFetch.
	Fetch Fetch
	// DefaultBranch names origin's default branch, which a new branch is made from; with nil, preparing a new branch
	// fails with ErrNoDefaultBranch.
	DefaultBranch DefaultBranch
	// Authorization is the value of the Authorization header of the fetches from origin that no run's request names a
	// key for: finding a work item's branch and measuring merged PRs.
	Authorization string
	// HiddenEnvs are the environment variables the git of a hand-over, and the pre-push hook it runs, do not get.
	HiddenEnvs []string
}

// Clone is one repo the runner works in. Its own clone is <Home>/clones/<owner>/<repo>, made from URL on first use.
type Clone struct {
	// Repo is the repo's owner/repo, matched case-insensitively.
	Repo string
	// URL is the remote the runner's clone fetches from and hands commits over to, its origin.
	URL string
	// Path is the configured clone, an earlier version's, only read: for its in-repo core.hooksPath and its unpushed work.
	Path string
}

// RemoveTmpDir removes dir, which must be a direct child of <home>/tmp, with all it holds, read-only folders
// included. Every step goes through an os.Root on <home>/tmp, so no symbolic link the agent left, nor dir itself being
// one, can make it touch anything outside that folder; a link is removed, never what it points at.
func RemoveTmpDir(home, dir string) error {
	tmpRoot := filepath.Join(home, "tmp")
	name := filepath.Base(dir)
	if name == "." || name == ".." || name == string(filepath.Separator) ||
		filepath.Join(tmpRoot, name) != filepath.Clean(dir) {
		return fmt.Errorf("remove temporary folder %s: not a folder directly under %s", dir, tmpRoot)
	}
	root, err := openTmpRoot(home)
	if err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	if root == nil {
		return nil
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	if !info.IsDir() {
		if err := root.Remove(name); err != nil {
			return fmt.Errorf("remove temporary folder %s: %w", dir, err)
		}
		return nil
	}
	err = root.RemoveAll(name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	if err := makeFoldersWritable(root, name); err != nil {
		return err
	}
	if err := root.RemoveAll(name); err != nil {
		return fmt.Errorf("remove temporary folder %s: %w", dir, err)
	}
	return nil
}

// makeFoldersWritable gives the owner full access to every real folder in the tree name under root, so its entries can
// be removed; fs.WalkDir does not follow symbolic links, and a link is never changed.
func makeFoldersWritable(root *os.Root, name string) error {
	// WalkDir visits a folder before reading it, so the chmod also lets it read a folder that had no read permission.
	return fs.WalkDir(root.FS(), name, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			err = root.Chmod(path, 0o700)
		}
		if err != nil {
			return fmt.Errorf("remove temporary folder %s: %w", filepath.Join(root.Name(), path), err)
		}
		return nil
	})
}

// removeRunTmp removes dir, a folder directly under <home>/tmp, with f's removal.
func (f *Folders) removeRunTmp(dir string) error {
	if f.RemoveTree != nil {
		return f.RemoveTree(f.Home, dir)
	}
	return RemoveTmpDir(f.Home, dir)
}

// RemoveLeftovers kills the processes working in each entry of <home>/tmp, then removes it, going on past one that
// will not go; a missing folder is fine. Its error joins the folders that could not be listed or removed.
func (f *Folders) RemoveLeftovers() error {
	log := f.logger()
	tmpRoot := filepath.Join(f.Home, "tmp")
	root, err := openTmpRoot(f.Home)
	if err != nil {
		return fmt.Errorf("list leftover temporary folders in %s: %w", tmpRoot, err)
	}
	if root == nil {
		return nil
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	_ = root.Close()
	if err != nil {
		return fmt.Errorf("list leftover temporary folders in %s: %w", tmpRoot, err)
	}
	var errs []error
	for _, e := range entries {
		dir := filepath.Join(tmpRoot, e.Name())
		killTmpProcesses(f.Home, e.Name(), log)
		if err := f.removeRunTmp(dir); err != nil {
			log.Error("remove leftover temporary folder", "path", dir, "err", err)
			errs = append(errs, fmt.Errorf("remove leftover temporary folder %s: %w", dir, err))
		}
	}
	return errors.Join(errs...)
}

// tmpPath is the run runID's TMPDIR. It stays short: a socket path under it, such as Chromium's SingletonSocket, has
// a limit of about 100 characters.
func (f *Folders) tmpPath(runID int64) string {
	return filepath.Join(f.Home, "tmp", strconv.FormatInt(runID, 10))
}

// PrepareTmp makes the run runID's temporary folder empty, readable by the engine's user only, and gives its path, the
// run's TMPDIR; a folder an earlier turn left there is removed first.
func (f *Folders) PrepareTmp(runID int64) (string, error) {
	dir := f.tmpPath(runID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", err
	}
	if err := f.removeRunTmp(dir); err != nil {
		return "", err
	}
	root, err := openTmpRoot(f.Home)
	if err != nil {
		return "", err
	}
	if root == nil {
		return "", fmt.Errorf("%s is missing", filepath.Dir(dir))
	}
	defer func() { _ = root.Close() }()
	if err := root.Mkdir(filepath.Base(dir), 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// ReleaseTmp kills the processes working inside the run runID's temporary folder, then removes it, logging and
// returning a failure, logged with the work item ref. A <home>/tmp that is a link or no folder is refused before any
// process is killed.
func (f *Folders) ReleaseTmp(ref string, runID int64) error {
	log := f.logger().With("work_item", ref, "run", runID)
	dir := f.tmpPath(runID)
	root, err := openTmpRoot(f.Home)
	if err != nil {
		log.Error("remove run temporary folder", "path", dir, "err", err)
		return fmt.Errorf("remove run temporary folder %s: %w", dir, err)
	}
	if root == nil {
		return nil
	}
	_ = root.Close()
	killTmpProcesses(f.Home, filepath.Base(dir), log)
	if err := f.removeRunTmp(dir); err != nil {
		log.Error("remove run temporary folder", "path", dir, "err", err)
		return err
	}
	return nil
}

// killTmpProcesses kills the processes working in <home>/tmp/<name>. Only home is resolved: resolving tmp as well
// could follow a link swapped in for it after it was checked, and kill processes outside home.
func killTmpProcesses(home, name string, log *slog.Logger) {
	abs, err := filepath.Abs(home)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		log.Error("stop processes in temporary folder", "path", filepath.Join(home, "tmp", name), "err", err)
		return
	}
	process.KillProcessesAt(filepath.Join(abs, "tmp", name), log)
}
