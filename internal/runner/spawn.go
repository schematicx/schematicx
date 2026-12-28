package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/worktree"
)

// prepareSpawn adds the checkout of the spawned run req.SpawnRunID in clone. A spawn with a Branch gets that local
// branch, started at the HEAD of its source's worktree, or at the head of the work item's branch when that worktree is
// gone; a branch an earlier turn made is checked out as it is. A spawn without one gets that commit detached.
func (f *Folders) prepareSpawn(ctx context.Context, clone string, req FolderRequest, log *slog.Logger,
) (Prepared, error) {
	worktreeDir := f.Path(req.Ref, req.SpawnRunID)
	if req.Branch != "" && f.foreignWorktree(worktreeDir) {
		if out, err := f.bringOverBranch(ctx, clone, Clone{}, req.Branch, worktreeDir); err != nil {
			return Prepared{}, &PrepareError{Step: StepBringOver, FirstLine: commandoutput.FirstLine(out, err), Err: err}
		}
	}
	var branchExisted bool
	if req.Branch != "" {
		var err error
		if branchExisted, err = worktree.HasBranch(ctx, clone, req.Branch); err != nil {
			return Prepared{}, &PrepareError{Step: StepSource, FirstLine: err.Error(), Err: err}
		}
	}
	var commit string
	if !branchExisted {
		var err error
		if commit, err = f.lockedSpawnSource(ctx, clone, req.Ref, f.Path(req.Ref, req.SourceSpawnRunID)); err != nil {
			return Prepared{}, &PrepareError{Step: StepSource, FirstLine: err.Error(), Err: err}
		}
	}
	if err := clearWorktreePath(ctx, clone, worktreeDir, log); err != nil {
		return Prepared{}, &PrepareError{Step: StepClear, FirstLine: err.Error(), Err: err}
	}
	prepared := Prepared{BranchExisted: req.Branch == "" || branchExisted, WorktreeExisted: worktree.Occupied(worktreeDir)}
	if out, err := worktree.AddSpawnCheckout(ctx, clone, worktreeDir, req.Branch, commit); err != nil {
		log.Error("add spawn worktree", "err", err, "output", out)
		if !errors.Is(err, worktree.ErrCloneBusy) {
			f.revertAdd(ctx, f.addition(clone, req, prepared), log)
		}
		return Prepared{}, &PrepareError{Step: StepAdd, FirstLine: commandoutput.FirstLine(out, err), Err: err}
	}
	return prepared, nil
}

// lockedSpawnSource is spawnSource holding the clone's lock, which the source's run holds while removing its worktree.
// A source worktree the old clone holds has its commits brought into the clone first.
func (f *Folders) lockedSpawnSource(ctx context.Context, clone, ref, sourceWorktree string) (string, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := f.fetchForeignHead(ctx, clone, sourceWorktree); err != nil {
		return "", err
	}
	return spawnSource(ctx, clone, ref, sourceWorktree)
}

// spawnSource is the commit a spawn reads: the HEAD of its source's worktree, else the head of the work item's branch.
func spawnSource(ctx context.Context, clone, ref, sourceWorktree string) (string, error) {
	if _, err := os.Stat(sourceWorktree); err == nil {
		out, err := worktree.Git(ctx, sourceWorktree, "rev-parse", "HEAD")
		if err != nil {
			return "", errors.New(commandoutput.FirstLine(out, err))
		}
		return strings.TrimSpace(out), nil
	}
	branch, err := worktree.FindBranch(ctx, clone, ref)
	if err != nil {
		return "", err
	}
	if branch == "" {
		return "", fmt.Errorf("neither the spawner's worktree nor a branch of %s is there", ref)
	}
	out, err := worktree.Git(ctx, clone, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", errors.New(commandoutput.FirstLine(out, err))
	}
	return strings.TrimSpace(out), nil
}
