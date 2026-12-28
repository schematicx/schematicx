package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/worktree"
)

// DefaultWorktreeRemoveLimit is how long removing a run's worktree may take before git is stopped.
const DefaultWorktreeRemoveLimit = time.Minute

// Work is everything done where the agents work, asked for by repo name, work item ref and run number: the runs'
// folders, the actions in them between turns, and the agents' turns and PR summaries. Its requests and answers are
// plain data. Set its fields before the first call; later changes to them apply from the next call.
type Work struct {
	// Home is the engine's home folder; worktrees go under <Home>/worktrees and temporary folders under <Home>/tmp.
	Home string
	// Clones are the repos' clones, in the config's order.
	Clones []Clone
	// ClaudeCommand is the claude program; empty means claude on PATH.
	ClaudeCommand string
	// CodexCommand is the codex program; empty means codex on PATH.
	CodexCommand string
	// HiddenEnvs are the environment variables no agent's program gets.
	HiddenEnvs []string
	// WorktreeRemoveLimit bounds each git step of removing a worktree; zero means DefaultWorktreeRemoveLimit.
	WorktreeRemoveLimit time.Duration
	// RemoveTree removes a folder directly under <home>/tmp; nil means RemoveTmpDir.
	RemoveTree func(home, dir string) error
	// Fetch brings origin's branches into a clone before a new branch is made; nil fails such a Prepare.
	Fetch Fetch
	// DefaultBranch names origin's default branch, which a new branch is made from; nil fails such a Prepare.
	DefaultBranch DefaultBranch
	// Logger receives what could not be cleaned up and the output lines a turn skips; nil discards them.
	Logger *slog.Logger
	// Now dates the turns' outputs; nil means time.Now.
	Now func() time.Time

	mu sync.Mutex
	// unlocks holds the release of each clone's lock LockClone took, by repo.
	unlocks map[string]func()
}

// PrepareFailure is the step of Prepare that failed and the first line of git's output, or of the error when git
// printed nothing.
type PrepareFailure struct {
	Step      PrepareStep
	FirstLine string
}

func (w *Work) folders() *Folders {
	limit := w.WorktreeRemoveLimit
	if limit <= 0 {
		limit = DefaultWorktreeRemoveLimit
	}
	return &Folders{
		Home: w.Home, Clones: w.Clones, WorktreeRemoveLimit: limit, Logger: w.Logger,
		RemoveTree: w.RemoveTree, Fetch: w.Fetch, DefaultBranch: w.DefaultBranch,
	}
}

func (w *Work) agents() *Agents {
	return &Agents{
		ClaudeCommand: w.ClaudeCommand, CodexCommand: w.CodexCommand, HiddenEnvs: w.HiddenEnvs, Folders: w.folders(),
		Logger: w.Logger, Now: w.Now,
	}
}

// Repos are the owner/repo names of the clones, in the config's order.
func (w *Work) Repos() []string {
	repos := make([]string, 0, len(w.Clones))
	for _, c := range w.Clones {
		repos = append(repos, c.Repo)
	}
	return repos
}

// ClonePath is the folder of repo's clone, matched case-insensitively, and whether there is one.
func (w *Work) ClonePath(repo string) (string, bool) {
	return w.folders().clone(repo)
}

// WorktreePath is the folder of the work item ref's own worktree.
func (w *Work) WorktreePath(ref string) string {
	return w.folders().Path(ref, 0)
}

// PrepareTmp makes the run runID's temporary folder, its TMPDIR, empty, as Folders.PrepareTmp does.
func (w *Work) PrepareTmp(runID int64) error {
	_, err := w.folders().PrepareTmp(runID)
	return err
}

// ReleaseTmp kills what works in the run runID's temporary folder and removes it, as Folders.ReleaseTmp does.
func (w *Work) ReleaseTmp(ref string, runID int64) { w.folders().ReleaseTmp(ref, runID) }

// RemoveLeftovers removes every run's temporary folder, as Folders.RemoveLeftovers does.
func (w *Work) RemoveLeftovers() { w.folders().RemoveLeftovers() }

// Exists reports whether the run's worktree is there and not empty.
func (w *Work) Exists(ref string, spawnRunID int64) bool { return w.folders().Exists(ref, spawnRunID) }

// Prepare checks req's branch out at the run's worktree as Folders.Prepare does. A step that failed is answered in
// the Failure of Prepared, with a nil error; the error is that of a request that could not be tried, such as
// ErrNoClone.
func (w *Work) Prepare(ctx context.Context, req FolderRequest) (Prepared, error) {
	prepared, err := w.folders().Prepare(ctx, req)
	var prepErr *PrepareError
	if errors.As(err, &prepErr) {
		return Prepared{Failure: &PrepareFailure{Step: prepErr.Step, FirstLine: prepErr.FirstLine}}, nil
	}
	return prepared, err
}

// Discard undoes what Prepare did for req, as Folders.Discard does.
func (w *Work) Discard(ctx context.Context, req FolderRequest, prepared Prepared) {
	w.folders().Discard(ctx, req, prepared)
}

// Release ends the run's use of its worktree, as Folders.Release does.
func (w *Work) Release(ctx context.Context, req FolderRequest, keepWork bool) {
	w.folders().Release(ctx, req, keepWork)
}

// Remove removes the run's worktree, as Folders.Remove does.
func (w *Work) Remove(ctx context.Context, repo, ref string, spawnRunID int64) {
	w.folders().Remove(ctx, repo, ref, spawnRunID)
}

// Prune prunes each clone's worktree list, as Folders.Prune does.
func (w *Work) Prune(ctx context.Context) { w.folders().Prune(ctx) }

// HasChanges reports whether the run's worktree holds changes git status shows.
func (w *Work) HasChanges(ctx context.Context, ref string, spawnRunID int64) (bool, error) {
	return w.folders().HasChanges(ctx, ref, spawnRunID)
}

// Head is the commit checked out in the run's worktree.
func (w *Work) Head(ctx context.Context, ref string, spawnRunID int64) (string, error) {
	return w.folders().Head(ctx, ref, spawnRunID)
}

// CheckedOutRef is the ref HEAD points at in the run's worktree, as Folders.CheckedOutRef says.
func (w *Work) CheckedOutRef(ctx context.Context, ref string, spawnRunID int64) (string, error) {
	return w.folders().CheckedOutRef(ctx, ref, spawnRunID)
}

// CommitCount counts the commits of revRange in the run's worktree.
func (w *Work) CommitCount(ctx context.Context, ref string, spawnRunID int64, revRange string) (int, error) {
	return w.folders().CommitCount(ctx, ref, spawnRunID, revRange)
}

// Diff is the run's worktree's diff against base, as Folders.Diff says.
func (w *Work) Diff(ctx context.Context, ref string, spawnRunID int64, base string) (string, error) {
	return w.folders().Diff(ctx, ref, spawnRunID, base)
}

// DiffStat is the run's worktree's diff stat against base, as Folders.DiffStat says.
func (w *Work) DiffStat(ctx context.Context, ref string, spawnRunID int64, base string) (string, error) {
	return w.folders().DiffStat(ctx, ref, spawnRunID, base)
}

// OnBranchWithPrefix reports whether the work item ref's worktree has a branch starting with prefix checked out.
func (w *Work) OnBranchWithPrefix(ctx context.Context, ref, prefix string) bool {
	return w.folders().OnBranchWithPrefix(ctx, ref, prefix)
}

// MergedSubtasks are the sub-issues merged into the run's checkout, as Folders.MergedSubtasks says.
func (w *Work) MergedSubtasks(ctx context.Context, repo, ref string, spawnRunID int64) (map[int]bool, error) {
	return w.folders().MergedSubtasks(ctx, repo, ref, spawnRunID)
}

// FindBranch is repo's clone's branch of the work item ref that is not a spawn's, or "" when it has none.
func (w *Work) FindBranch(ctx context.Context, repo, ref string) (string, error) {
	return w.folders().FindBranch(ctx, repo, ref)
}

// LockClone takes repo's clone's lock, so the git calls until UnlockClone see no other run's in between. A second
// LockClone of the same repo waits for the first's UnlockClone.
func (w *Work) LockClone(ctx context.Context, repo string) error {
	clone, ok := w.folders().clone(repo)
	if !ok {
		return fmt.Errorf("no clone of %s is in the config", repo)
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.unlocks == nil {
		w.unlocks = map[string]func(){}
	}
	w.unlocks[strings.ToLower(repo)] = unlock
	return nil
}

// UnlockClone releases the lock LockClone took on repo's clone; it does nothing when none is held.
func (w *Work) UnlockClone(repo string) {
	w.mu.Lock()
	unlock, ok := w.unlocks[strings.ToLower(repo)]
	delete(w.unlocks, strings.ToLower(repo))
	w.mu.Unlock()
	if ok {
		unlock()
	}
}

// OriginHead is the branch refs/remotes/origin/HEAD points at in repo's clone, without "origin/".
func (w *Work) OriginHead(ctx context.Context, repo string) (string, error) {
	return w.folders().OriginHead(ctx, repo)
}

// FirstParentLog is the first-parent history of ref in repo's clone, as Folders.FirstParentLog says.
func (w *Work) FirstParentLog(ctx context.Context, repo, ref string) (string, error) {
	return w.folders().FirstParentLog(ctx, repo, ref)
}

// CommitDiff is commit's diff against its first parent in repo's clone, as Folders.CommitDiff says.
func (w *Work) CommitDiff(ctx context.Context, repo, commit string) (string, error) {
	return w.folders().CommitDiff(ctx, repo, commit)
}

// MergeSpawn merges a spawned run's branch into the checkout req names, as Folders.MergeSpawn does.
func (w *Work) MergeSpawn(ctx context.Context, req MergeRequest) (MergeResult, error) {
	return w.folders().MergeSpawn(ctx, req)
}

// PrepareDesignFolder makes the run's design folder, git-ignored, as Folders.PrepareDesignFolder does.
func (w *Work) PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error {
	return w.folders().PrepareDesignFolder(ctx, ref, spawnRunID)
}

// SaveDesignFile writes content as name into the run's design folder, as Folders.SaveDesignFile does.
func (w *Work) SaveDesignFile(ref string, spawnRunID int64, name string, content []byte) error {
	return w.folders().SaveDesignFile(ref, spawnRunID, name, content)
}

// Unavailable is why provider's program cannot be found, "" when it can.
func (w *Work) Unavailable(provider string) string { return w.agents().Unavailable(provider) }

// Start starts the turn req under ctx, as Agents.Start does.
func (w *Work) Start(ctx context.Context, req TurnRequest) *Turn { return w.agents().Start(ctx, req) }

// Summarize runs claude on req's prompt in the work item's worktree, as Agents.Summarize does.
func (w *Work) Summarize(ctx context.Context, req SummaryRequest) (string, error) {
	return w.agents().Summarize(ctx, req)
}
