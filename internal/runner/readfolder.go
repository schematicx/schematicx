package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/worktree"
)

// ReadPath is the read folder of run runID, which works on a work item with no repo yet: each repo it reads is checked
// out at <owner>/<repo> under it. It is the run's own, so two runs never share a checkout.
func (f *Folders) ReadPath(runID int64) string {
	return filepath.Join(f.Home, "reads", strconv.FormatInt(runID, 10))
}

// readCheckout is the checkout of repo, as owner/repo, in the read folder dir.
func readCheckout(dir, repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return filepath.Join(dir, owner, name)
}

// repoName is repo spelt as the runner's Clones name it.
func (f *Folders) repoName(repo string) string {
	c, _ := f.config(repo)
	return c.Repo
}

// prepareRead makes run req.RunID's read folder anew, with one checkout of origin's default branch, detached, of each
// of req.Repos. A failure leaves no read folder. Its error is a *PrepareError, or ErrNoClone.
func (f *Folders) prepareRead(ctx context.Context, req FolderRequest) (Prepared, error) {
	log := f.runLog(req)
	dir := f.ReadPath(req.RunID)
	if err := f.removeRead(req.RunID, log); err != nil {
		return Prepared{}, &PrepareError{Step: StepClear, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Prepared{}, &PrepareError{Step: StepAdd, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	for _, repo := range req.Repos {
		if err := f.addReadCheckout(ctx, repo, dir, req.Authorization); err != nil {
			log.Error("add read checkout", "repo", repo, "err", err)
			if removeErr := f.removeRead(req.RunID, log); removeErr != nil {
				log.Error("remove read folder", "err", removeErr)
			}
			return Prepared{}, err
		}
	}
	return Prepared{}, nil
}

// addReadCheckout checks origin's default branch of repo out, detached, at <dir>/<owner>/<repo>, in a clone that shares
// the objects of the runner's clone, so its removal touches nothing of that clone, and that has no remote.
func (f *Folders) addReadCheckout(ctx context.Context, repo, dir, authorization string) error {
	clone, err := f.readyClone(ctx, repo, authorization)
	if errors.Is(err, ErrNoClone) {
		return fmt.Errorf("prepare read folder: %w", err)
	}
	if err != nil {
		return &PrepareError{Step: StepClone, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	into := readCheckout(dir, f.repoName(repo))
	if err := os.MkdirAll(filepath.Dir(into), 0o700); err != nil {
		return &PrepareError{Step: StepAdd, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	commit, out, err := f.cloneDefaultBranch(ctx, clone, into, authorization)
	if err == nil {
		// The runner's clone is writable and other runs work from it; a read checkout must not push to it.
		out, err = worktree.Git(ctx, into, "remote", "remove", "origin")
	}
	if err == nil {
		out, err = worktree.Git(ctx, into, "checkout", "--quiet", "--detach", commit)
	}
	if err != nil {
		return &PrepareError{Step: StepAdd, FirstLine: commandoutput.FirstLine(out, err), Err: err}
	}
	return nil
}

// cloneDefaultBranch fetches origin into clone, holding its lock, and clones clone at into without a checkout, and
// gives the commit of origin's default branch, or git's output and error.
func (f *Folders) cloneDefaultBranch(ctx context.Context, clone, into, authorization string) (commit, out string,
	err error,
) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", "", err
	}
	defer unlock()
	if out, err := f.fetch()(ctx, clone, authorization, 0); err != nil {
		return "", out, err
	}
	base, err := f.defaultBranch()(ctx, clone, authorization)
	if err != nil {
		return "", "", err
	}
	out, err = worktree.Git(ctx, clone, "rev-parse", "--verify", "--end-of-options", "refs/remotes/origin/"+base+"^{commit}")
	if err != nil {
		return "", out, err
	}
	commit = strings.TrimSpace(out)
	if out, err := worktree.Git(ctx, clone, "clone", "--quiet", "--shared", "--no-checkout", "--", clone, into); err != nil {
		return "", out, err
	}
	return commit, "", nil
}

// releaseRead ends run runID's use of its read folder: it kills the processes working in it, and removes it unless
// keepWork.
func (f *Folders) releaseRead(req FolderRequest, keepWork bool) error {
	log := f.runLog(req)
	if keepWork {
		process.KillProcessesIn(f.ReadPath(req.RunID), log)
		return nil
	}
	if err := f.removeRead(req.RunID, log); err != nil {
		log.Error("remove read folder", "path", f.ReadPath(req.RunID), "err", err)
		return err
	}
	return nil
}

// removeRead kills the processes working in run runID's read folder, then removes it with all it holds, through an
// os.Root on <Home>/reads, so no link in it reaches outside; a missing folder is fine.
func (f *Folders) removeRead(runID int64, log *slog.Logger) error {
	dir := f.ReadPath(runID)
	root, err := openHomeRoot(f.Home, "reads")
	if err != nil {
		return fmt.Errorf("remove read folder %s: %w", dir, err)
	}
	if root == nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	name := filepath.Base(dir)
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	process.KillProcessesIn(dir, log)
	err = root.RemoveAll(name)
	if errors.Is(err, fs.ErrPermission) {
		if err := makeFoldersWritable(root, name); err != nil {
			return err
		}
		err = root.RemoveAll(name)
	}
	if err != nil {
		return fmt.Errorf("remove read folder %s: %w", dir, err)
	}
	return nil
}
