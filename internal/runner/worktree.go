package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/schematicx/schematicx/internal/commandoutput"
	"github.com/schematicx/schematicx/internal/process"
	"github.com/schematicx/schematicx/internal/worktree"
)

// FolderRequest names a run's worktree and, for Prepare, the branch to check out in it. With no Repo it names the run's
// read folder (ReadPath) instead, holding a checkout of each of Repos.
type FolderRequest struct {
	// Repo is the owner/repo whose clone holds the worktree, matched case-insensitively.
	Repo string
	// Repos are the owner/repo names checked out in the read folder of a request with no Repo, each at origin's
	// default branch.
	Repos []string
	// Ref is the work item's ref, which names the worktree.
	Ref string
	// RunID is the run working in the worktree, for the logs.
	RunID int64
	// SpawnRunID is the spawned run whose own checkout this is, or 0 for the work item's own worktree.
	SpawnRunID int64
	// Branch is checked out in the worktree, made from origin's default branch unless BranchMade. A spawn's Branch is
	// its own, started at its source commit unless the clone has it; empty checks the source commit out detached.
	Branch string
	// BranchMade is whether an earlier run made Branch, whose commits a new checkout keeps.
	BranchMade bool
	// SourceSpawnRunID is the spawned run whose checkout a spawn starts from, or 0 for the work item's own worktree.
	SourceSpawnRunID int64
	// SpawnerRunID is the run that spawned a spawn. When that run worked in a read folder, before the work item had a
	// repo, and its source worktree is not there, the spawn starts at the HEAD of its checkout of Repo there.
	SpawnerRunID int64
	// Authorization is the value of the Authorization header the run's fetches from origin send: the run's key.
	Authorization string
}

// PrepareStep is the step of Prepare that failed.
type PrepareStep string

const (
	// StepClear is clearing a leftover folder at the worktree's path.
	StepClear PrepareStep = "clear"
	// StepAdd is git worktree add.
	StepAdd PrepareStep = "add"
	// StepSource is finding the commit a spawn starts from.
	StepSource PrepareStep = "source"
	// StepClone is making the runner's clone of the repo.
	StepClone PrepareStep = "clone"
	// StepOldWork is finding work an earlier version left in an old worktree or the old clone, as an *OldWorkError.
	StepOldWork PrepareStep = "old work"
)

// PrepareError is why Prepare could not check the branch out.
type PrepareError struct {
	Step PrepareStep
	// FirstLine is the first line of git's output, or of the error when git printed nothing.
	FirstLine string
	Err       error
}

func (e *PrepareError) Error() string {
	return fmt.Sprintf("%s worktree: %v", e.Step, e.Err)
}

func (e *PrepareError) Unwrap() error { return e.Err }

// Prepared is what was at the run's worktree before Prepare, for Discard. Unknown counts as there, so a discard never
// deletes what may not be Prepare's own. Failure, set by Work.Prepare only, is why the branch was not checked out.
type Prepared struct {
	BranchExisted, WorktreeExisted bool
	Failure                        *PrepareFailure
}

// ErrNoClone is the error of a request whose repo has no clone.
var ErrNoClone = errors.New("no clone of the repo")

// ErrNoFetch is the error of preparing a new branch with Folders that have no Fetch.
var ErrNoFetch = errors.New("no fetch from origin is set")

// ErrNoDefaultBranch is the error of preparing a new branch with Folders that have no DefaultBranch.
var ErrNoDefaultBranch = errors.New("no read of origin's default branch is set")

func (f *Folders) logger() *slog.Logger {
	if f.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return f.Logger
}

// Fetch runs git fetch from origin with refspecs in clone, within limit when it is positive, sending authorization as
// each request's Authorization header when it is set, and returns git's output.
type Fetch func(ctx context.Context, clone, authorization string, limit time.Duration, refspecs ...string) (string,
	error)

func (f *Folders) fetch() Fetch {
	if f.Fetch != nil {
		return f.Fetch
	}
	return func(context.Context, string, string, time.Duration, ...string) (string, error) { return "", ErrNoFetch }
}

// DefaultBranch reads the name of the branch origin's HEAD points at for clone, sending authorization as Fetch does.
type DefaultBranch func(ctx context.Context, clone, authorization string) (string, error)

func (f *Folders) defaultBranch() DefaultBranch {
	if f.DefaultBranch != nil {
		return f.DefaultBranch
	}
	return func(context.Context, string, string) (string, error) { return "", ErrNoDefaultBranch }
}

func (f *Folders) runLog(req FolderRequest) *slog.Logger {
	return f.logger().With("work_item", req.Ref, "run", req.RunID)
}

// Path is where a run of the work item ref works: the work item's own worktree on its main line, or, for the spawned
// run spawnRunID, a checkout of the spawned run's own. It is under <Home>/checkouts, so the worktrees an earlier version
// made in the old clone, under <Home>/worktrees, are never in the way and never touched.
func (f *Folders) Path(ref string, spawnRunID int64) string {
	if spawnRunID == 0 {
		return filepath.Join(f.Home, "checkouts", ref)
	}
	return filepath.Join(f.Home, "checkouts", fmt.Sprintf("%s-spawn-%d", ref, spawnRunID))
}

// Exists reports whether the run's worktree is there and not empty.
func (f *Folders) Exists(ref string, spawnRunID int64) bool {
	return worktree.Occupied(f.Path(ref, spawnRunID))
}

// Prepare checks req.Branch out at the run's worktree under ctx, clearing a leftover folder at its path first, and
// gives what was there before, to pass to Discard. A spawn's checkout is prepared as prepareSpawn says. Work of the work
// item an earlier version left outside the runner's clone fails it first, as checkOldWork says. A failed add is undone
// unless the clone was busy. Its error is a *PrepareError, or ErrNoClone.
func (f *Folders) Prepare(ctx context.Context, req FolderRequest) (Prepared, error) {
	if req.Repo == "" {
		return f.prepareRead(ctx, req)
	}
	clone, err := f.readyClone(ctx, req.Repo, req.Authorization)
	if errors.Is(err, ErrNoClone) {
		return Prepared{}, fmt.Errorf("prepare worktree of %s: %w", req.Ref, err)
	}
	if err != nil {
		return Prepared{}, &PrepareError{Step: StepClone, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	log := f.runLog(req)
	c, _ := f.config(req.Repo)
	if err := f.checkOldWork(ctx, clone, c, req.Ref, req.Authorization); err != nil {
		log.Error("find old work", "err", err)
		return Prepared{}, &PrepareError{Step: StepOldWork, FirstLine: err.Error(), Err: err}
	}
	if req.SpawnRunID != 0 {
		return f.prepareSpawn(ctx, clone, req, log)
	}
	worktreeDir := f.Path(req.Ref, req.SpawnRunID)
	branchExisted, err := worktree.HasBranch(ctx, clone, req.Branch)
	if err != nil {
		branchExisted = true
	}
	if err := clearWorktreePath(ctx, clone, worktreeDir, log); err != nil {
		log.Error("clear worktree path", "err", err)
		return Prepared{}, &PrepareError{Step: StepClear, FirstLine: commandoutput.FirstLine("", err), Err: err}
	}
	prepared := Prepared{BranchExisted: branchExisted, WorktreeExisted: worktree.Occupied(worktreeDir)}
	fetchAll := func(ctx context.Context, clone string) (string, error) {
		return f.fetch()(ctx, clone, req.Authorization, 0)
	}
	defaultBranch := func(ctx context.Context, clone string) (string, error) {
		return f.defaultBranch()(ctx, clone, req.Authorization)
	}
	if out, err := worktree.Add(ctx, clone, req.Branch, worktreeDir, req.BranchMade, fetchAll, defaultBranch); err != nil {
		log.Error("add worktree", "err", err, "output", out)
		if !errors.Is(err, worktree.ErrCloneBusy) {
			f.revertAdd(ctx, f.addition(clone, req, prepared), log)
		}
		return Prepared{}, &PrepareError{Step: StepAdd, FirstLine: commandoutput.FirstLine(out, err), Err: err}
	}
	return prepared, nil
}

// WaitForClone waits until no other git call holds repo's clone, such as another work item's clean-up, without
// holding it after, so another may take it first. A repo with no clone path has nothing to wait for.
func (f *Folders) WaitForClone(ctx context.Context, repo string) error {
	clone, ok := f.ClonePath(repo)
	if !ok {
		return nil
	}
	unlock, err := worktree.LockClone(ctx, clone)
	if err != nil {
		return err
	}
	unlock()
	return nil
}

// Discard undoes what Prepare did for req: the worktree and the branch it made, unless prepared says they were there.
func (f *Folders) Discard(ctx context.Context, req FolderRequest, prepared Prepared) {
	log := f.runLog(req)
	if req.Repo == "" {
		if err := f.removeRead(req.RunID, log); err != nil {
			log.Error("discard read folder", "err", err)
		}
		return
	}
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		log.Error("discard worktree", "err", "no clone of "+req.Repo+" is in the config")
		return
	}
	f.revertAdd(ctx, f.addition(clone, req, prepared), log)
}

func (f *Folders) addition(clone string, req FolderRequest, prepared Prepared) worktree.Addition {
	return worktree.Addition{
		Clone: clone, Branch: req.Branch, Worktree: f.Path(req.Ref, req.SpawnRunID),
		BranchExisted: prepared.BranchExisted, WorktreeExisted: prepared.WorktreeExisted,
	}
}

// Release ends the run's use of its worktree: it kills the processes working in it and keeps it when keepWork, or else
// removes it, holding the clone's lock either way so a spawn's git read in the worktree is never cut off. Its error is
// a removal that failed, also logged step by step, or a repo with no clone.
func (f *Folders) Release(ctx context.Context, req FolderRequest, keepWork bool) error {
	if req.Repo == "" {
		return f.releaseRead(req, keepWork)
	}
	log := f.runLog(req)
	clone, ok := f.ClonePath(req.Repo)
	if !ok {
		return fmt.Errorf("release worktree of %s: %w %s", req.Ref, ErrNoClone, req.Repo)
	}
	worktreeDir := f.Path(req.Ref, req.SpawnRunID)
	if keepWork {
		f.killRunProcesses(ctx, clone, worktreeDir, log)
		return nil
	}
	return f.removeRunWorktree(ctx, clone, worktreeDir, log)
}

// Remove removes the run's worktree from the clone of repo, when it is still there, without taking the clone's lock.
// Its error is a removal that failed, also logged step by step, or a repo with no clone.
func (f *Folders) Remove(ctx context.Context, repo, ref string, spawnRunID int64) error {
	worktreeDir := f.Path(ref, spawnRunID)
	if _, err := os.Stat(worktreeDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	clone, ok := f.ClonePath(repo)
	if !ok {
		return fmt.Errorf("remove worktree of %s: %w %s", ref, ErrNoClone, repo)
	}
	return f.gitRemoveWorktree(ctx, clone, worktreeDir, f.logger().With("work_item", ref))
}

// removeMerged removes the spawned run's worktree from the clone of repo once its work is committed, for a caller
// that already holds the clone's lock.
func (f *Folders) removeMerged(ctx context.Context, repo, ref string, spawnRunID int64) error {
	worktreeDir := f.Path(ref, spawnRunID)
	clone, ok := f.ClonePath(repo)
	if !ok {
		return fmt.Errorf("remove worktree %s: %w %s", worktreeDir, ErrNoClone, repo)
	}
	return f.gitRemoveWorktree(ctx, clone, worktreeDir, f.logger().With("worktree", worktreeDir))
}

// Prune removes each of the runner's clones' records of worktrees whose folders are gone, going on past a clone it
// fails in. Its error joins those failures.
func (f *Folders) Prune(ctx context.Context) error {
	var errs []error
	for _, c := range f.Clones {
		clone, ok := f.ClonePath(c.Repo)
		if !ok || !isClone(clone) {
			continue
		}
		if out, err := worktree.Prune(ctx, clone); err != nil {
			errs = append(errs, fmt.Errorf("prune worktrees of %s: %s", clone, commandoutput.FirstLine(out, err)))
		}
	}
	return errors.Join(errs...)
}

// removeRunWorktree is gitRemoveWorktree holding the clone's lock, so a spawn never reads its source commit from the
// worktree while git removes it.
func (f *Folders) removeRunWorktree(ctx context.Context, clone, worktreeDir string, log *slog.Logger) error {
	var err error
	f.underCloneLock(ctx, clone, log, func() { err = f.gitRemoveWorktree(ctx, clone, worktreeDir, log) })
	return err
}

// killRunProcesses is process.KillProcessesIn holding the clone's lock, so a spawn's git read in the worktree is never
// killed.
func (f *Folders) killRunProcesses(ctx context.Context, clone, worktreeDir string, log *slog.Logger) {
	f.underCloneLock(ctx, clone, log, func() { process.KillProcessesIn(worktreeDir, log) })
}

// underCloneLock runs cleanup holding the clone's lock, or without it once the lock stays held past the removal limit.
func (f *Folders) underCloneLock(ctx context.Context, clone string, log *slog.Logger, cleanup func()) {
	unlock, err := worktree.LockCloneWithin(ctx, clone, f.WorktreeRemoveLimit)
	if err != nil {
		log.Warn("clean up the worktree without the clone's lock", "err", err)
		cleanup()
		return
	}
	defer unlock()
	cleanup()
}

// gitRemoveWorktree kills the processes working inside worktreeDir, then force-removes it from clone within the
// removal limit, even after ctx is done, logging and returning a failure.
func (f *Folders) gitRemoveWorktree(ctx context.Context, clone, worktreeDir string, log *slog.Logger) error {
	err := worktree.Remove(ctx, clone, worktreeDir, f.WorktreeRemoveLimit, log)
	logCleanup(log, err)
	if err != nil {
		return fmt.Errorf("remove worktree %s: %w", worktreeDir, err)
	}
	return nil
}

// revertAdd is worktree.Undo within the removal limit, logging each step that failed.
func (f *Folders) revertAdd(ctx context.Context, a worktree.Addition, log *slog.Logger) {
	logCleanup(log, worktree.Undo(ctx, a, f.WorktreeRemoveLimit, log))
}

// logCleanup logs each *worktree.StepError err holds, a joined error or one.
func logCleanup(log *slog.Logger, err error) {
	if err == nil {
		return
	}
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	}
	for _, err := range errs {
		var step *worktree.StepError
		switch {
		case !errors.As(err, &step):
			log.Error("clean up worktree", "err", err)
		case step.Limit > 0:
			log.Error(step.Step+": stopped at its time limit", "limit", step.Limit, "err", step.Err, "output", step.Output)
		case step.Branch != "":
			log.Error(step.Step, "branch", step.Branch, "err", step.Err, "output", step.Output)
		default:
			log.Error(step.Step, "err", step.Err, "output", step.Output)
		}
	}
}

// clearWorktreePath is worktree.ClearLeftoverFolder, logging a folder it removed.
func clearWorktreePath(ctx context.Context, clone, worktreeDir string, log *slog.Logger) error {
	removed, err := worktree.ClearLeftoverFolder(ctx, clone, worktreeDir)
	if removed {
		log.Warn("removed a leftover folder at the worktree path", "path", worktreeDir)
	}
	return err
}
