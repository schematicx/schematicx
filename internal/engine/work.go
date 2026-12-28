package engine

import (
	"context"
	"strings"

	"github.com/schematicx/schematicx/internal/runner"
)

// Work is everything done where the agents work: the runs' folders, named by repo, work item ref and run number, the
// actions in them between turns, and the agents' turns and PR summaries. Its requests and answers are plain data, so
// it can be another program's; runner.Work is one.
type Work interface {
	// Repos are the owner/repo names of the repos with a clone, in the config's order.
	Repos() []string

	// PrepareTmp makes the run runID's temporary folder, its TMPDIR, empty.
	PrepareTmp(runID int64) error
	// ReleaseTmp kills what works in the run runID's temporary folder and removes it, logging a failure with ref.
	ReleaseTmp(ref string, runID int64)
	// RemoveLeftovers removes every run's temporary folder.
	RemoveLeftovers()
	// Exists reports whether the run's worktree is there and not empty.
	Exists(ref string, spawnRunID int64) bool
	// Prepare checks req's branch out at the run's worktree; a step that failed is in the answer's Failure.
	Prepare(ctx context.Context, req runner.FolderRequest) (runner.Prepared, error)
	// Discard undoes what Prepare did for req, keeping what prepared says was there.
	Discard(ctx context.Context, req runner.FolderRequest, prepared runner.Prepared)
	// Release ends the run's use of its worktree, removing it unless keepWork.
	Release(ctx context.Context, req runner.FolderRequest, keepWork bool)
	// Remove removes the run's worktree.
	Remove(ctx context.Context, repo, ref string, spawnRunID int64)
	// Prune prunes each clone's worktree list.
	Prune(ctx context.Context)

	HasChanges(ctx context.Context, ref string, spawnRunID int64) (bool, error)
	Head(ctx context.Context, ref string, spawnRunID int64) (string, error)
	// PushFacts reads the work item's own worktree for a push of req's branch, under its clone's lock.
	PushFacts(ctx context.Context, req runner.PushRequest) (runner.PushFacts, error)
	Diff(ctx context.Context, ref string, spawnRunID int64, base string) (string, error)
	DiffStat(ctx context.Context, ref string, spawnRunID int64, base string) (string, error)
	OnBranchWithPrefix(ctx context.Context, ref, prefix string) bool
	MergedSubtasks(ctx context.Context, repo, ref string, spawnRunID int64) (map[int]bool, error)
	FindBranch(ctx context.Context, repo, ref string) (string, error)
	MergeSpawn(ctx context.Context, req runner.MergeRequest) (runner.MergeResult, error)
	PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error
	SaveDesignFile(ref string, spawnRunID int64, name string, content []byte) error

	// LockClone takes repo's clone's lock until UnlockClone, for measuring PRs.
	LockClone(ctx context.Context, repo string) error
	UnlockClone(repo string)
	OriginHead(ctx context.Context, repo string) (string, error)
	FirstParentLog(ctx context.Context, repo, ref string) (string, error)
	CommitDiff(ctx context.Context, repo, commit string) (string, error)

	// Unavailable is why provider's program cannot be found, "" when it can.
	Unavailable(provider string) string
	// Start starts the agent's turn req under ctx; ending ctx stops it.
	Start(ctx context.Context, req runner.TurnRequest) *runner.Turn
	// Summarize has claude answer req's prompt as text in the work item's own worktree.
	Summarize(ctx context.Context, req runner.SummaryRequest) (string, error)
}

// repos are the owner/repo names of the repos with a clone; none without Work.
func (r *Engine) repos() []string {
	if r.Work == nil {
		return nil
	}
	return r.Work.Repos()
}

// repo is the configured name of repo, which GitHub treats case-insensitively, and whether it has a clone.
func (r *Engine) repo(repo string) (string, bool) {
	for _, name := range r.repos() {
		if strings.EqualFold(name, repo) {
			return name, true
		}
	}
	return "", false
}
