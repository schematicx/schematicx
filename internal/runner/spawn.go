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
// branch, started at the HEAD of its source's worktree, or when that worktree is gone at the HEAD of its spawner's
// checkout of the repo in the spawner's read folder, or else at the head of the work item's branch; a branch an earlier turn made, or one only the clone's copy of origin has, is checked out as it is. A spawn
// without one gets that commit detached.
func (f *Folders) prepareSpawn(ctx context.Context, clone string, req FolderRequest, log *slog.Logger,
) (Prepared, error) {
	worktreeDir := f.Path(req.Ref, req.SpawnRunID)
	var branchExisted bool
	if req.Branch != "" {
		var err error
		if branchExisted, err = f.lockedSpawnBranch(ctx, clone, req.Branch); err != nil {
			return Prepared{}, &PrepareError{Step: StepSource, FirstLine: err.Error(), Err: err}
		}
	}
	var commit string
	if !branchExisted {
		var err error
		sources := []string{f.Path(req.Ref, req.SourceSpawnRunID)}
		if req.SpawnerRunID != 0 {
			sources = append(sources, readCheckout(f.ReadPath(req.SpawnerRunID), f.repoName(req.Repo)))
		}
		if commit, err = lockedSpawnSource(ctx, clone, req.Ref, sources); err != nil {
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

// lockedSpawnBranch reports whether clone has the spawn's branch, made first from the clone's copy of origin's when it
// has only that, as for a branch pushed by hand, holding the clone's lock.
func (f *Folders) lockedSpawnBranch(ctx context.Context, clone, branch string) (bool, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return false, err
	}
	defer unlock()
	if out, err := f.originBranch(ctx, clone, branch, false, ""); err != nil {
		return false, fmt.Errorf("make %s from origin's: %s", branch, commandoutput.FirstLine(out, err))
	}
	return worktree.HasBranch(ctx, clone, branch)
}

// lockedSpawnSource is spawnSource holding the clone's lock, which the source's run holds while removing its worktree.
func lockedSpawnSource(ctx context.Context, clone, ref string, sources []string) (string, error) {
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return "", err
	}
	defer unlock()
	return spawnSource(ctx, clone, ref, sources)
}

// spawnSource is the commit a spawn reads: the HEAD of the first of the checkouts sources that is there, else the head
// of the work item's branch.
func spawnSource(ctx context.Context, clone, ref string, sources []string) (string, error) {
	for _, source := range sources {
		if _, err := os.Stat(source); err != nil {
			continue
		}
		out, err := worktree.Git(ctx, source, "rev-parse", "HEAD")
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
