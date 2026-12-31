package runner

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/worktree"
)

// DefaultWorktreeRemoveLimit is how long removing a run's worktree may take before git is stopped.
const DefaultWorktreeRemoveLimit = time.Minute

// Work is everything done where the agents work, asked for by repo name, work item ref and run number: the runs'
// folders, the actions in them between turns, and the agents' turns and PR summaries. Its requests and answers are
// plain data. Set its fields before the first call; later changes to them apply from the next call.
type Work struct {
	// Home is the engine's home folder; the runner's clones go under <Home>/clones, worktrees under <Home>/checkouts
	// and temporary folders under <Home>/tmp.
	Home string
	// Clones are the repos, in the config's order.
	Clones []Clone
	// Origin, when set, is the address a repo not in Clones is reached at with git, as <Origin>/git/<owner>/<repo>.git,
	// its clone's origin; unset, only Clones' repos are served.
	Origin string
	// ClaudeCommand is the claude program; empty means claude on PATH.
	ClaudeCommand string
	// CodexCommand is the codex program; empty means codex on PATH.
	CodexCommand string
	// HiddenEnvs are the environment variables, beside GitHubKeyEnvs, that no agent's program, git or hook gets.
	HiddenEnvs []string
	// CurrentHiddenEnvs, when set, gives more such variables, read at each call.
	CurrentHiddenEnvs func() []string
	// WorktreeRemoveLimit bounds each git step of removing a worktree; zero means DefaultWorktreeRemoveLimit.
	WorktreeRemoveLimit time.Duration
	// RemoveTree removes a folder directly under <home>/tmp; nil means RemoveTmpDir.
	RemoveTree func(home, dir string) error
	// Fetch brings origin's branches into a clone before a new branch is made, and the default branch before measuring
	// PRs; nil fails such a Prepare, and measures with what the clone has.
	Fetch Fetch
	// DefaultBranch names origin's default branch, which a new branch is made from; nil fails such a Prepare.
	DefaultBranch DefaultBranch
	// Authorization is the value of the Authorization header of the fetches from origin that no run's request names a
	// key for: finding a work item's branch and measuring merged PRs.
	Authorization string
	// Logger receives what could not be cleaned up and the output lines a turn skips; nil discards them.
	Logger *slog.Logger
	// Now dates the turns' outputs; nil means time.Now.
	Now func() time.Time
}

// PrepareFailure is the step of Prepare that failed and the first line of git's output, or of the error when git
// printed nothing.
type PrepareFailure struct {
	Step      PrepareStep
	FirstLine string
	// CloneBusy is a failure on finding the clone held by another git call under NoCloneWait, before any change.
	CloneBusy bool
}

// GitHubKeyEnvs are the environment variables that may hold the main GitHub key, which only the gateway uses.
var GitHubKeyEnvs = []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN"}

func (w *Work) hiddenEnvs() []string {
	hidden := slices.Concat(GitHubKeyEnvs, w.HiddenEnvs)
	if w.CurrentHiddenEnvs != nil {
		hidden = append(hidden, w.CurrentHiddenEnvs()...)
	}
	return hidden
}

// gitContext is ctx under which the runner's git, and the hooks it runs, get none of the hidden variables.
func (w *Work) gitContext(ctx context.Context) context.Context {
	return worktree.WithoutEnv(ctx, w.hiddenEnvs()...)
}

func (w *Work) folders() *Folders {
	limit := w.WorktreeRemoveLimit
	if limit <= 0 {
		limit = DefaultWorktreeRemoveLimit
	}
	return &Folders{
		Home: w.Home, Clones: w.Clones, Origin: w.Origin, WorktreeRemoveLimit: limit, Logger: w.Logger,
		RemoveTree: w.RemoveTree, Fetch: w.Fetch, DefaultBranch: w.DefaultBranch,
		Authorization: w.Authorization, HiddenEnvs: w.hiddenEnvs(),
	}
}

func (w *Work) agents() *Agents {
	return &Agents{
		ClaudeCommand: w.ClaudeCommand, CodexCommand: w.CodexCommand, HiddenEnvs: w.hiddenEnvs(),
		CurrentHiddenEnvs: w.CurrentHiddenEnvs, Folders: w.folders(), Logger: w.Logger, Now: w.Now,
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

// ClonePath is the folder of the runner's own clone of repo, matched case-insensitively, and whether repo has one, as
// Folders.ClonePath says; the clone itself is made by the first request that needs it.
func (w *Work) ClonePath(repo string) (string, bool) {
	return w.folders().ClonePath(repo)
}

// ReadPath is run runID's read folder, as Folders.ReadPath says.
func (w *Work) ReadPath(runID int64) string {
	return w.folders().ReadPath(runID)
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
func (w *Work) ReleaseTmp(ref string, runID int64) error { return w.folders().ReleaseTmp(ref, runID) }

// RemoveLeftovers removes every run's temporary folder, as Folders.RemoveLeftovers does.
func (w *Work) RemoveLeftovers() error { return w.folders().RemoveLeftovers() }

// Exists reports whether the run's worktree is there and not empty.
func (w *Work) Exists(ref string, spawnRunID int64) bool { return w.folders().Exists(ref, spawnRunID) }

// Prepare checks req's branch out at the run's worktree as Folders.Prepare does. A step that failed is answered in
// the Failure of Prepared, with a nil error; the error is that of a request that could not be tried, such as
// ErrNoClone.
func (w *Work) Prepare(ctx context.Context, req FolderRequest) (Prepared, error) {
	prepared, err := w.folders().Prepare(w.gitContext(ctx), req)
	var prepErr *PrepareError
	if errors.As(err, &prepErr) {
		return Prepared{Failure: &PrepareFailure{
			Step: prepErr.Step, FirstLine: prepErr.FirstLine, CloneBusy: errors.Is(prepErr.Err, worktree.ErrCloneBusy),
		}}, nil
	}
	return prepared, err
}

// WaitForClone waits until no other git call holds repo's clone, as Folders.WaitForClone does.
func (w *Work) WaitForClone(ctx context.Context, repo string) error {
	return w.folders().WaitForClone(ctx, repo)
}

// Discard undoes what Prepare did for req, as Folders.Discard does.
func (w *Work) Discard(ctx context.Context, req FolderRequest, prepared Prepared) {
	w.folders().Discard(w.gitContext(ctx), req, prepared)
}

// Release ends the run's use of its worktree, as Folders.Release does.
func (w *Work) Release(ctx context.Context, req FolderRequest, keepWork bool) error {
	return w.folders().Release(w.gitContext(ctx), req, keepWork)
}

// Remove removes the run's worktree, as Folders.Remove does.
func (w *Work) Remove(ctx context.Context, repo, ref string, spawnRunID int64) error {
	return w.folders().Remove(w.gitContext(ctx), repo, ref, spawnRunID)
}

// Prune prunes each clone's worktree list, as Folders.Prune does.
func (w *Work) Prune(ctx context.Context) error { return w.folders().Prune(w.gitContext(ctx)) }

// HasChanges reports whether the run's worktree holds changes git status shows.
func (w *Work) HasChanges(ctx context.Context, ref string, spawnRunID int64) (bool, error) {
	return w.folders().HasChanges(w.gitContext(ctx), ref, spawnRunID)
}

// Head is the commit checked out in the run's worktree.
func (w *Work) Head(ctx context.Context, ref string, spawnRunID int64) (string, error) {
	return w.folders().Head(w.gitContext(ctx), ref, spawnRunID)
}

// PushFacts reads the work item's own worktree for a push under its clone's lock, as Folders.PushFacts does.
func (w *Work) PushFacts(ctx context.Context, req PushRequest) (PushFacts, error) {
	return w.folders().PushFacts(w.gitContext(ctx), req)
}

// HandOver pushes req's commit from the run's checkout to origin's refs/runs/<run>/<branch>, as Folders.HandOver does.
// A failing pre-push hook or a refused push is answered in HandedOver, with a nil error.
func (w *Work) HandOver(ctx context.Context, req HandOverRequest) (HandedOver, error) {
	return w.folders().HandOver(w.gitContext(ctx), req)
}

// Pushed records that origin's branch is at commit in the clone, as Folders.Pushed does.
func (w *Work) Pushed(ctx context.Context, req PushRequest, commit string) error {
	return w.folders().Pushed(w.gitContext(ctx), req, commit)
}

// Diff is the run's worktree's diff against base, as Folders.Diff says, as bytes: git's output need not be UTF-8,
// which a JSON string would not keep.
func (w *Work) Diff(ctx context.Context, ref string, spawnRunID int64, base string) ([]byte, error) {
	diff, err := w.folders().Diff(w.gitContext(ctx), ref, spawnRunID, base)
	if err != nil {
		return nil, err
	}
	return []byte(diff), nil
}

// DiffStat is the run's worktree's diff stat against base, as Folders.DiffStat says.
func (w *Work) DiffStat(ctx context.Context, ref string, spawnRunID int64, base string) (string, error) {
	return w.folders().DiffStat(w.gitContext(ctx), ref, spawnRunID, base)
}

// OnBranchWithPrefix reports whether the work item ref's worktree has a branch starting with prefix checked out.
func (w *Work) OnBranchWithPrefix(ctx context.Context, ref, prefix string) (bool, error) {
	return w.folders().OnBranchWithPrefix(w.gitContext(ctx), ref, prefix)
}

// MergedSubtasks are the sub-issues merged into the run's checkout, as Folders.MergedSubtasks says.
func (w *Work) MergedSubtasks(ctx context.Context, repo, ref string, spawnRunID int64) (map[int]bool, error) {
	return w.folders().MergedSubtasks(w.gitContext(ctx), repo, ref, spawnRunID)
}

// FindBranch is repo's clone's branch of the work item ref that is not a spawn's, or "" when it has none.
func (w *Work) FindBranch(ctx context.Context, repo, ref string) (string, error) {
	return w.folders().FindBranch(w.gitContext(ctx), repo, ref)
}

// MeasureMerged reads the squash commits of req's PRs in its repo's clone, as Folders.MeasureMerged does.
func (w *Work) MeasureMerged(ctx context.Context, req MeasureRequest) (Measured, error) {
	return w.folders().MeasureMerged(w.gitContext(ctx), req)
}

// MergeSpawn merges a spawned run's branch into the checkout req names, as Folders.MergeSpawn does.
func (w *Work) MergeSpawn(ctx context.Context, req MergeRequest) (MergeResult, error) {
	return w.folders().MergeSpawn(w.gitContext(ctx), req)
}

// MergedSpawnLeft reports whether a spawned run's worktree is left with all its work merged, as
// Folders.MergedSpawnLeft does.
func (w *Work) MergedSpawnLeft(ctx context.Context, req MergeRequest) (bool, error) {
	return w.folders().MergedSpawnLeft(w.gitContext(ctx), req)
}

// PrepareDesignFolder makes the run's design folder, git-ignored, as Folders.PrepareDesignFolder does.
func (w *Work) PrepareDesignFolder(ctx context.Context, ref string, spawnRunID int64) error {
	return w.folders().PrepareDesignFolder(w.gitContext(ctx), ref, spawnRunID)
}

// SaveDesignFile writes content as name into the run's design folder, as Folders.SaveDesignFile does.
func (w *Work) SaveDesignFile(ref string, spawnRunID int64, name string, content []byte) error {
	return w.folders().SaveDesignFile(ref, spawnRunID, name, content)
}

// Unavailable is why provider's program cannot be found, "" when it can.
func (w *Work) Unavailable(provider string) string { return w.agents().Unavailable(provider) }

// Announcement is the announcement of a runner on w with places places: why each provider's program that cannot be
// found cannot, as found now.
func (w *Work) Announcement(places int) Announcement {
	a := Announcement{Places: places}
	for _, provider := range []string{agentcli.ProviderClaude, agentcli.ProviderCodex} {
		if reason := w.Unavailable(provider); reason != "" {
			if a.Unavailable == nil {
				a.Unavailable = map[string]string{}
			}
			a.Unavailable[provider] = reason
		}
	}
	return a
}

// Start starts the turn req under ctx, as Agents.Start does.
func (w *Work) Start(ctx context.Context, req TurnRequest) *Turn {
	return w.agents().Start(w.gitContext(ctx), req)
}

// Summarize runs claude on req's prompt in the work item's worktree, as Agents.Summarize does.
func (w *Work) Summarize(ctx context.Context, req SummaryRequest) (string, error) {
	return w.agents().Summarize(w.gitContext(ctx), req)
}
