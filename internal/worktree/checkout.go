package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
)

// StepError is a failed git step of a worktree's cleanup, with git's output, so the caller can log each step.
type StepError struct {
	// Step names what failed: "remove worktree", "prune worktrees" or "delete branch".
	Step   string
	Output string
	Err    error
	// Branch is the branch a "delete branch" step was deleting.
	Branch string
	// Limit is the time limit the step stopped at, or 0 when it failed by itself.
	Limit time.Duration
}

func (e *StepError) Error() string {
	if e.Limit > 0 {
		return fmt.Sprintf("%s: stopped at its time limit of %s: %v", e.Step, e.Limit, e.Err)
	}
	return fmt.Sprintf("%s: %v", e.Step, e.Err)
}

func (e *StepError) Unwrap() error { return e.Err }

// Addition is a git worktree add of Branch at Worktree in Clone, with what was there before it.
type Addition struct {
	Clone, Branch, Worktree string
	// Unknown counts as existing, so an undo never deletes what may not be the add's own.
	BranchExisted, WorktreeExisted bool
}

// Add checks branch out at worktreeDir. When an earlier run of the work item made the branch and the clone has it, it
// is checked out as it is, keeping its commits, with no fetch. Otherwise fetch runs first, always, since the clone's
// copy of origin's branch may be stale: a made branch is then made from origin's copy when origin has it, so a retry
// goes on from its latest commit there; else the branch is made new from origin's default branch, named by
// defaultBranch, and git refuses a branch of that name that is already there, as it is not this work item's. It
// returns git's output, or fetch's when the fetch fails, in which case it makes no branch or worktree.
func Add(ctx context.Context, clone, branch, worktreeDir string, branchMade bool,
	fetch func(ctx context.Context, clone string) (string, error),
	defaultBranch func(ctx context.Context, clone string) (string, error),
) (string, error) {
	// Two first visits fetching and adding in one clone at once fail on git's ref locks.
	unlock, err := LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	if branchMade && hasRef(ctx, clone, "refs/heads/"+branch) {
		return Git(ctx, clone, "worktree", "add", worktreeDir, branch)
	}
	if out, err := fetch(ctx, clone); err != nil {
		return out, err
	}
	if branchMade && hasRef(ctx, clone, "refs/remotes/origin/"+branch) {
		return Git(ctx, clone, "worktree", "add", "--no-track", "-b", branch, worktreeDir, "origin/"+branch)
	}
	base, err := defaultBranch(ctx, clone)
	if err != nil {
		return "", err
	}
	return Git(ctx, clone, "worktree", "add", "-b", branch, worktreeDir, "origin/"+base)
}

func hasRef(ctx context.Context, clone, ref string) bool {
	_, err := Git(ctx, clone, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// AddSpawnCheckout adds worktreeDir in clone, one git call in the clone at a time: on branch, made at commit when
// commit is not "", or with commit detached when branch is "". It returns git's output.
func AddSpawnCheckout(ctx context.Context, clone, worktreeDir, branch, commit string) (string, error) {
	unlock, err := LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	switch {
	case branch == "":
		return Git(ctx, clone, "worktree", "add", "--detach", worktreeDir, commit)
	case commit == "":
		return Git(ctx, clone, "worktree", "add", worktreeDir, branch)
	default:
		return Git(ctx, clone, "worktree", "add", "-b", branch, worktreeDir, commit)
	}
}

// Undo removes the worktree folder and the branch a git worktree add made, unless they existed before it, and prunes
// the worktree's record. Each step runs within limit, even after ctx is done, and a failed step does not stop the
// next: the error joins a *StepError per failed step, in order.
func Undo(ctx context.Context, a Addition, limit time.Duration, log *slog.Logger) error {
	var errs []error
	if _, err := os.Stat(a.Worktree); err == nil && !a.WorktreeExisted {
		errs = append(errs, Remove(ctx, a.Clone, a.Worktree, limit, log))
	}
	if out, err := boundedGit(ctx, limit, a.Clone, "worktree", "prune"); err != nil {
		errs = append(errs, &StepError{Step: "prune worktrees", Output: out, Err: err})
	}
	if a.BranchExisted {
		return errors.Join(errs...)
	}
	checkCtx, cancel := removeLimitContext(ctx, limit)
	exists, err := HasBranch(checkCtx, a.Clone, a.Branch)
	cancel()
	if err != nil || !exists {
		return errors.Join(errs...)
	}
	if out, err := boundedGit(ctx, limit, a.Clone, "branch", "-D", a.Branch); err != nil {
		errs = append(errs, &StepError{Step: "delete branch", Output: out, Err: err, Branch: a.Branch})
	}
	return errors.Join(errs...)
}

// Remove kills the processes working inside worktreeDir, logging to log, then force-removes it from clone within
// limit, even after ctx is done. Its error is a *StepError.
func Remove(ctx context.Context, clone, worktreeDir string, limit time.Duration, log *slog.Logger) error {
	process.KillProcessesIn(worktreeDir, log)
	ctx, cancel := removeLimitContext(ctx, limit)
	defer cancel()
	out, err := Git(ctx, clone, "worktree", "remove", "--force", worktreeDir)
	if err == nil {
		return nil
	}
	stepErr := &StepError{Step: "remove worktree", Output: out, Err: err}
	if ctx.Err() != nil {
		stepErr.Limit = limit
	}
	return stepErr
}

// Prune removes git's records of clone's worktrees whose folders are gone, returning git's output.
func Prune(ctx context.Context, clone string) (string, error) {
	return Git(ctx, clone, "worktree", "prune")
}

// ClearLeftoverFolder removes the folder at worktreeDir when git in clone doesn't know it as a worktree, such as one a
// leftover process recreated, since git worktree add refuses a non-empty path, and reports whether it removed one. A
// registered worktree, and anything at the path that is not a folder, is kept.
func ClearLeftoverFolder(ctx context.Context, clone, worktreeDir string) (bool, error) {
	info, err := os.Lstat(worktreeDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat worktree path: %w", err)
	}
	if !info.IsDir() {
		return false, nil
	}
	out, err := Git(ctx, clone, "worktree", "list", "--porcelain")
	if err != nil {
		return false, fmt.Errorf("list worktrees: %s", commandoutput.FirstLine(out, err))
	}
	want := resolvedPath(worktreeDir)
	for line := range strings.Lines(out) {
		path, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "worktree ")
		if ok && resolvedPath(path) == want {
			return false, nil
		}
	}
	if err := os.RemoveAll(worktreeDir); err != nil {
		return false, fmt.Errorf("remove leftover folder %s: %w", worktreeDir, err)
	}
	return true, nil
}

// resolvedPath is path with its symbolic links resolved, or path itself when that fails.
func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// Occupied reports whether dir holds anything, or may: git worktree add checks out into an empty or missing dir only.
func Occupied(dir string) bool {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || len(entries) > 0
}
