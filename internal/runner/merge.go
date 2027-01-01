package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/worktree"
)

// MergeRequest names a spawned run's branch to merge, the checkout it merges into and the sub-issue it builds.
type MergeRequest struct {
	Repo string
	Ref  string
	// IntoRunID is the spawned run whose checkout takes the merge, 0 for the work item's own worktree.
	IntoRunID  int64
	SpawnRunID int64
	Branch     string
	Number     int
	Title      string
	// Authorization is the value of the Authorization header a fetch from origin sends: the merging run's key.
	Authorization string
}

// MergeResult is a merge of a spawn's branch: the merge commit's short name, git's message when it conflicted and was
// aborted, or NothingNew when the branch holds no commit the worktree's HEAD lacks. SpawnLeft is why the spawn's
// worktree could not be removed once its work was committed, whatever came of the merge, "" when it was.
type MergeResult struct {
	Commit, Conflict string
	NothingNew       bool
	SpawnLeft        string
}

// MergeSpawn commits what the spawned run left uncommitted in its worktree, when it is still there, onto its branch and
// removes that worktree, makes the branch from origin's when the clone has none, then merges the branch into the
// checkout IntoRunID names without fast-forward, the merge commit carrying the trailer Subtask: #<n>. A merge that fails
// is aborted, leaving the worktree's HEAD and status as they were. Both commits are made as factory.CommitName and
// factory.CommitEmail where git's settings name nobody, without changing them. The git calls hold the clone's lock, as they move refs of the clone.
func (f *Folders) MergeSpawn(ctx context.Context, req MergeRequest) (res MergeResult, err error) {
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return MergeResult{}, fmt.Errorf("merge %s of %s: %w %s", req.Branch, req.Ref, ErrNoClone, req.Repo)
	}
	worktreeDir := f.Path(req.Ref, req.IntoRunID)
	spawnWorktree := f.Path(req.Ref, req.SpawnRunID)
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return MergeResult{}, err
	}
	defer unlock()
	var spawnLeft string
	defer func() { res.SpawnLeft = spawnLeft }()
	c, _ := f.config(req.Repo)
	if err := setAll(ctx, clone, stale(ctx, clone, cloneSettings(ctx, c, clone))); err != nil {
		return MergeResult{}, err
	}
	trailer := fmt.Sprintf("Subtask: #%d", req.Number)
	if _, err := os.Stat(spawnWorktree); err == nil {
		changed, err := f.HasChanges(ctx, req.Ref, req.SpawnRunID)
		if err != nil {
			return MergeResult{}, err
		}
		if changed {
			if out, err := worktree.Git(ctx, spawnWorktree, "add", "-A"); err != nil {
				return MergeResult{}, errors.New(commandoutput.FirstLine(out, err))
			}
			identity, err := fallbackIdentity(ctx, spawnWorktree)
			if err != nil {
				return MergeResult{}, err
			}
			msg := fmt.Sprintf("Commit the work left uncommitted for #%d", req.Number)
			if out, err := worktree.Git(ctx, spawnWorktree, append(identity, "commit", "--quiet", "-m", msg, "-m",
				trailer)...); err != nil {
				return MergeResult{}, errors.New(commandoutput.FirstLine(out, err))
			}
		}
		if err := f.removeMerged(ctx, req.Repo, req.Ref, req.SpawnRunID); err != nil {
			spawnLeft = err.Error()
		}
	}
	if out, err := f.originBranch(ctx, clone, req.Branch, true, req.Authorization); err != nil {
		return MergeResult{}, fmt.Errorf("make %s from origin's: %s", req.Branch, commandoutput.FirstLine(out, err))
	}
	// git merge --no-ff makes no commit for a branch HEAD already holds, which would leave #<n> without its trailer.
	if _, err := worktree.Git(ctx, worktreeDir, "merge-base", "--is-ancestor", "refs/heads/"+req.Branch, "HEAD"); err == nil {
		return MergeResult{NothingNew: true}, nil
	}
	before, err := worktree.Git(ctx, worktreeDir, "status", "--porcelain")
	if err != nil {
		return MergeResult{}, errors.New(commandoutput.FirstLine(before, err))
	}
	identity, err := fallbackIdentity(ctx, worktreeDir)
	if err != nil {
		return MergeResult{}, err
	}
	msg := fmt.Sprintf("Merge #%d: %s", req.Number, strings.TrimSpace(req.Title))
	out, err := worktree.Git(ctx, worktreeDir, append(identity, "merge", "--no-ff", "--no-edit", "-m", msg, "-m", trailer,
		"refs/heads/"+req.Branch)...)
	if err != nil {
		return MergeResult{Conflict: abortMerge(ctx, worktreeDir, before, out)}, nil
	}
	head, err := worktree.Git(ctx, worktreeDir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return MergeResult{}, errors.New(commandoutput.FirstLine(head, err))
	}
	return MergeResult{Commit: strings.TrimSpace(head)}, nil
}

// MergedSpawnLeft reports whether the spawned run's worktree is still there with nothing uncommitted and its branch
// held by the checkout IntoRunID names, so removing it loses no work.
func (f *Folders) MergedSpawnLeft(ctx context.Context, req MergeRequest) (bool, error) {
	if _, err := os.Stat(f.Path(req.Ref, req.SpawnRunID)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	changed, err := f.HasChanges(ctx, req.Ref, req.SpawnRunID)
	if err != nil || changed {
		return false, err
	}
	out, err := worktree.Git(ctx, f.Path(req.Ref, req.IntoRunID), "merge-base", "--is-ancestor",
		"refs/heads/"+req.Branch, "HEAD")
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	}
	return false, errors.New(commandoutput.FirstLine(out, err))
}

// abortMerge aborts the failed merge in worktreeDir, whose output was out, and answers git's message, saying so when
// the status is not before's afterwards.
func abortMerge(ctx context.Context, worktreeDir, before, out string) string {
	message := strings.TrimSpace(out)
	if message == "" {
		message = "git merge failed"
	}
	// A merge git refused before starting, as over uncommitted changes, leaves no MERGE_HEAD and nothing to abort.
	if _, err := worktree.Git(ctx, worktreeDir, "rev-parse", "--quiet", "--verify", "MERGE_HEAD"); err == nil {
		if abortOut, err := worktree.Git(ctx, worktreeDir, "merge", "--abort"); err != nil {
			return message + "\nThe merge could not be aborted: " + commandoutput.FirstLine(abortOut, err)
		}
	}
	if after, err := worktree.Git(ctx, worktreeDir, "status", "--porcelain"); err != nil || after != before {
		return message + "\nThe worktree's status differs from before the merge; check it with git status."
	}
	return message
}
