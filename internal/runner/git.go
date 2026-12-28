package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/worktree"
)

// HasChanges reports whether the run's worktree holds changes git status shows; its error is git's first line, as when
// the folder is no git checkout.
func (f *Folders) HasChanges(ctx context.Context, ref string, spawnRunID int64) (bool, error) {
	out, err := worktree.Git(ctx, f.Path(ref, spawnRunID), "status", "--porcelain")
	if err != nil {
		return false, errors.New(commandoutput.FirstLine(out, err))
	}
	return strings.TrimSpace(out) != "", nil
}

// Head is the commit checked out in the run's worktree; its error is git's first line.
func (f *Folders) Head(ctx context.Context, ref string, spawnRunID int64) (string, error) {
	out, err := worktree.Git(ctx, f.Path(ref, spawnRunID), "rev-parse", "HEAD")
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(out, err))
	}
	return strings.TrimSpace(out), nil
}

// OnBranchWithPrefix reports whether the work item ref's own worktree is there with a branch whose name starts with
// prefix checked out.
func (f *Folders) OnBranchWithPrefix(ctx context.Context, ref, prefix string) bool {
	return worktree.OnBranchWithPrefix(ctx, f.Path(ref, 0), prefix)
}

// MergedSubtasks is the numbers that commits of the work item ref's branch name in a `Subtask: #<n>` trailer, read in
// the run's worktree or, when it is gone, in repo's clone; nil when the branch is not there yet or repo has no clone.
func (f *Folders) MergedSubtasks(ctx context.Context, repo, ref string, spawnRunID int64) (map[int]bool, error) {
	dir := f.Path(ref, spawnRunID)
	if _, err := os.Stat(dir); err != nil {
		clone, ok := f.ClonePath(repo)
		if !ok || !isClone(clone) {
			return nil, nil
		}
		dir = clone
	}
	branch, err := worktree.FindBranch(ctx, dir, ref)
	if err != nil || branch == "" {
		return nil, err
	}
	out, err := worktree.Git(ctx, dir, "log", "--format=%(trailers:key=Subtask,valueonly)", "refs/heads/"+branch)
	if err != nil {
		return nil, errors.New(commandoutput.FirstLine(out, err))
	}
	merged := map[int]bool{}
	for line := range strings.SplitSeq(out, "\n") {
		digits, ok := strings.CutPrefix(strings.TrimSpace(line), "#")
		if n, err := strconv.Atoi(digits); ok && err == nil {
			merged[n] = true
		}
	}
	return merged, nil
}

// CheckedOutRef is the full name of the branch checked out in the run's worktree, such as refs/heads/main; its error is
// git's first line, as on a detached HEAD.
func (f *Folders) CheckedOutRef(ctx context.Context, ref string, spawnRunID int64) (string, error) {
	out, err := worktree.Git(ctx, f.Path(ref, spawnRunID), "symbolic-ref", "HEAD")
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(out, err))
	}
	return strings.TrimSpace(out), nil
}

// CommitCount is the number of commits in revRange, such as refs/remotes/origin/main..HEAD, read in the run's
// worktree; its error is git's first line, as when a side of the range is unknown.
func (f *Folders) CommitCount(ctx context.Context, ref string, spawnRunID int64, revRange string) (int, error) {
	out, err := gitStdout(ctx, f.Path(ref, spawnRunID), "rev-list", "--count", revRange)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("count commits in %s: %w", revRange, err)
	}
	return n, nil
}

// Diff is the change of the run's worktree's HEAD since it left origin/<base>; its error is git's first line, as when
// origin has no base.
func (f *Folders) Diff(ctx context.Context, ref string, spawnRunID int64, base string) (string, error) {
	return f.diff(ctx, ref, spawnRunID, "origin/"+base+"...HEAD")
}

// DiffStat is Diff's stat: the files changed and their lines added and removed.
func (f *Folders) DiffStat(ctx context.Context, ref string, spawnRunID int64, base string) (string, error) {
	return f.diff(ctx, ref, spawnRunID, "--stat", "origin/"+base+"...HEAD")
}

func (f *Folders) diff(ctx context.Context, ref string, spawnRunID int64, args ...string) (string, error) {
	out, err := worktree.Git(ctx, f.Path(ref, spawnRunID), append([]string{"diff"}, args...)...)
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(out, err))
	}
	return out, nil
}

// gitStdout runs git in dir and gives its standard output alone, so a warning such as an ambiguous ref's is no part of
// it; its error is git's first line.
func gitStdout(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(stderr.String()+string(out), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)))
	}
	return string(out), nil
}

// PushRequest names the work item ref's branch in repo and the base branch on origin its PR goes into.
type PushRequest struct {
	Repo, Ref, Branch, Base string
}

// PushFacts are what tells whether the work item's own worktree can be pushed, read together: the ref HEAD points at,
// whether the tree has changes, the commits beyond origin/<base> and those of the branch not on origin/<branch>, and
// HEAD's commit. Each read that failed leaves its value zero and git's first line in its Error.
type PushFacts struct {
	CheckedOutRef      string
	CheckedOutRefError string
	Changed            bool
	ChangesError       string
	AheadOfBase        int
	AheadOfBaseError   string
	Unpushed           int
	UnpushedError      string
	Head               string
	HeadError          string
}

// PushFacts reads req's work item's own worktree under its clone's lock, so no other run moves a ref in between.
func (f *Folders) PushFacts(ctx context.Context, req PushRequest) (PushFacts, error) {
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return PushFacts{}, fmt.Errorf("read push facts of %s: %w %s", req.Ref, ErrNoClone, req.Repo)
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return PushFacts{}, err
	}
	defer unlock()
	var facts PushFacts
	facts.CheckedOutRef, facts.CheckedOutRefError = withErrorText(f.CheckedOutRef(ctx, req.Ref, 0))
	facts.Changed, facts.ChangesError = withErrorText(f.HasChanges(ctx, req.Ref, 0))
	facts.AheadOfBase, facts.AheadOfBaseError = withErrorText(
		f.CommitCount(ctx, req.Ref, 0, "refs/remotes/origin/"+req.Base+"..HEAD"))
	facts.Unpushed, facts.UnpushedError = withErrorText(
		f.CommitCount(ctx, req.Ref, 0, "refs/remotes/origin/"+req.Branch+"..refs/heads/"+req.Branch))
	facts.Head, facts.HeadError = withErrorText(f.Head(ctx, req.Ref, 0))
	return facts, nil
}

func withErrorText[T any](v T, err error) (T, string) {
	if err != nil {
		var zero T
		return zero, err.Error()
	}
	return v, ""
}
