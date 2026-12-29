package engine

import (
	"context"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// FirstCleanupRetry is how long after its first failed try a clean-up is tried again; each further failure doubles
// the wait, up to MaxCleanupRetry.
const (
	FirstCleanupRetry = time.Minute
	MaxCleanupRetry   = time.Hour
)

// cleanupBackoff is the wait before the next try of a clean-up whose tries failed attempts times.
func cleanupBackoff(attempts int) time.Duration {
	wait := FirstCleanupRetry
	for i := 1; i < attempts && wait < MaxCleanupRetry; i++ {
		wait *= 2
	}
	return min(wait, MaxCleanupRetry)
}

// cleanupBoard holds the clean-ups being carried out, by id, and how many each work item ref has. Its zero value is
// ready.
type cleanupBoard struct {
	mu    sync.Mutex
	going map[int64]factory.Cleanup
	refs  map[string]int
	// idle holds, for each ref with clean-ups going, the channel closed once its last one ends.
	idle map[string]chan struct{}
	// leftovers counts the removals of every temporary folder going.
	leftovers int
	// claims are the runs Recover found running whose leftover worktree is read for an unrecorded branch before the
	// worktree's removal.
	claims map[int64]bool
	all    sync.WaitGroup
	// sending is held from storing or reading clean-ups to marking them going, so a clean-up a run's end sends at once
	// is never also taken by sendDueCleanups.
	sending sync.Mutex
}

// start marks c going and reports true, or false when it already is.
func (b *cleanupBoard) start(c factory.Cleanup) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.going[c.ID]; ok {
		return false
	}
	if b.going == nil {
		b.going = map[int64]factory.Cleanup{}
		b.refs = map[string]int{}
		b.idle = map[string]chan struct{}{}
	}
	b.going[c.ID] = c
	if b.refs[c.WorkItem] == 0 {
		b.idle[c.WorkItem] = make(chan struct{})
	}
	b.refs[c.WorkItem]++
	if c.Kind == factory.CleanupRemoveLeftovers {
		b.leftovers++
	}
	b.all.Add(1)
	return true
}

func (b *cleanupBoard) finish(c factory.Cleanup) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.going, c.ID)
	b.refs[c.WorkItem]--
	if b.refs[c.WorkItem] == 0 {
		close(b.idle[c.WorkItem])
		delete(b.idle, c.WorkItem)
		delete(b.refs, c.WorkItem)
	}
	if c.Kind == factory.CleanupRemoveLeftovers {
		b.leftovers--
	}
	b.all.Done()
}

// claimBefore has the removal of run runID's worktree read it for an unrecorded branch first (claimBranch).
func (b *cleanupBoard) claimBefore(runID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.claims == nil {
		b.claims = map[int64]bool{}
	}
	b.claims[runID] = true
}

// claimPending reports whether c removes a worktree that is to be read for an unrecorded branch first.
func (b *cleanupBoard) claimPending(c factory.Cleanup) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return c.Kind == factory.CleanupRemove && c.SpawnRunID == 0 && b.claims[c.RunID]
}

func (b *cleanupBoard) claimDone(runID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.claims, runID)
}

// waitRef waits until no clean-up of ref is going, or ctx ends.
func (b *cleanupBoard) waitRef(ctx context.Context, ref string) error {
	b.mu.Lock()
	idle, ok := b.idle[ref]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// clearingTmp reports whether a removal of every temporary folder is going, which would remove a new run's TMPDIR.
func (b *cleanupBoard) clearingTmp() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.leftovers > 0
}

// wait waits until every clean-up going has ended.
func (b *cleanupBoard) wait() {
	b.all.Wait()
}

// cleanUp stores c, which the engine sends to a runner on its next wake and tries again until it is carried out.
func (r *Engine) cleanUp(ctx context.Context, c factory.Cleanup) error {
	_, err := r.Store.AddCleanup(ctx, c, r.now())
	return err
}

// cleanUpNow stores c and sends it at once, without waiting for its answer, as cleanUp does on a wake. Called before
// the run that leaves the folder ends, it is going before any later run of the work item asks its first action, which
// waits for it (act), so the next run never prepares its worktree before the last one's is removed. It is tried again
// as cleanUp's are. storeCtx is for the store, ctx for the action. Its error is only a failing store.
func (r *Engine) cleanUpNow(ctx, storeCtx context.Context, c factory.Cleanup) error {
	r.cleanups.sending.Lock()
	defer r.cleanups.sending.Unlock()
	at := r.now()
	id, err := r.Store.AddCleanup(storeCtx, c, at)
	if err != nil {
		return err
	}
	c.ID, c.NextTry, c.CreatedAt = id, at, at
	if r.actionHolder(c.WorkItem) != "" && r.cleanups.start(c) {
		go r.carryOutCleanup(ctx, c, false)
	}
	return nil
}

// sendDueCleanups sends each due clean-up not going yet as an action of its own, once a runner is announced to carry
// it out, and returns without waiting for their answers. The error is only a failing store.
func (r *Engine) sendDueCleanups(ctx context.Context) error {
	r.cleanups.sending.Lock()
	defer r.cleanups.sending.Unlock()
	due, err := r.Store.DueCleanups(ctx, r.now())
	if err != nil {
		return err
	}
	for _, c := range due {
		if r.actionHolder(c.WorkItem) == "" {
			continue
		}
		// Marked going before CleanupSuperseded reads the store, so a run starting in the folder after that read
		// finds it going and its actions wait for it (act).
		if !r.cleanups.start(c) {
			continue
		}
		go r.carryOutCleanup(ctx, c, true)
	}
	return nil
}

// carryOutCleanup asks c of its runner outside its work item's queue and for an ended run too, and deletes it once
// carried out; a failure or a lost answer is recorded and makes it due again after cleanupBackoff. With
// checkSuperseded, a clean-up whose folder is in use again is deleted instead: a later turn's work is there.
func (r *Engine) carryOutCleanup(ctx context.Context, c factory.Cleanup, checkSuperseded bool) {
	defer func() {
		r.cleanups.finish(c)
		if c.Kind == factory.CleanupRemoveLeftovers {
			r.Wake()
		}
	}()
	storeCtx := context.WithoutCancel(ctx)
	log := r.logger().With("cleanup", c.ID, "kind", c.Kind, "work_item", c.WorkItem, "run", c.RunID)
	superseded := false
	if checkSuperseded {
		var err error
		if superseded, err = r.Store.CleanupSuperseded(storeCtx, c.ID); err != nil {
			log.Error("read whether a clean-up is superseded", "err", err)
			return
		}
	}
	if superseded {
		r.cleanups.claimDone(c.RunID)
	} else {
		var failure string
		if r.cleanups.claimPending(c) {
			if failure = r.claimBranch(ctx, c.RunID, c.WorkItem); failure == "" {
				r.cleanups.claimDone(c.RunID)
			}
		}
		if failure == "" {
			failure = r.askFailure(ctx, c.WorkItem, c.RunID, cleanupRequest(c))
		}
		if failure != "" {
			next := r.now().Add(cleanupBackoff(c.Attempts + 1))
			log.Warn("a clean-up failed and will be tried again", "err", failure, "next_try", next)
			if err := r.Store.FailCleanup(storeCtx, c.ID, failure, next); err != nil {
				log.Error("record a failed clean-up", "err", err)
			}
			return
		}
	}
	if err := r.Store.DeleteCleanup(storeCtx, c.ID); err != nil {
		log.Error("delete a clean-up", "err", err)
	}
}

// askFailure asks req of the runner of ref for run runID, as ask does, and answers why it failed or was not
// answered, "" when it was carried out.
func (r *Engine) askFailure(ctx context.Context, ref string, runID int64, req runner.ActionRequest) string {
	answer, answered, err := r.ask(ctx, ref, runID, req)
	switch {
	case err != nil:
		return err.Error()
	case !answered:
		return errNoAnswer.Error()
	}
	return answer.Failure
}

// claimBranch records the work item ref's branch as made by run runID when ref's leftover worktree has a branch with
// ref's prefix checked out: a run stopped between making the branch and recording it would otherwise leave every
// retry refusing it. It answers why the worktree could not be read, "" when it was.
func (r *Engine) claimBranch(ctx context.Context, runID int64, ref string) string {
	answer, answered, err := r.ask(ctx, ref, runID, runner.ActionRequest{
		Kind: runner.ActionOnBranchWithPrefix, Ref: ref, Prefix: factory.BranchPrefix(ref),
	})
	switch {
	case err != nil:
		return err.Error()
	case !answered:
		return errNoAnswer.Error()
	case answer.Failure != "":
		return answer.Failure
	}
	if !answer.Bool {
		return ""
	}
	if err := r.Store.MarkBranchMade(context.WithoutCancel(ctx), runID); err != nil {
		return err.Error()
	}
	return ""
}

func cleanupRequest(c factory.Cleanup) runner.ActionRequest {
	switch c.Kind {
	case factory.CleanupRelease:
		return runner.ActionRequest{
			Kind: runner.ActionRelease, Ref: c.WorkItem, KeepWork: c.KeepWork,
			Folder: runner.FolderRequest{Repo: c.Repo, Ref: c.WorkItem, RunID: c.RunID, SpawnRunID: c.SpawnRunID},
		}
	case factory.CleanupReleaseTmp:
		return runner.ActionRequest{Kind: runner.ActionReleaseTmp, Ref: c.WorkItem, RunID: c.RunID}
	case factory.CleanupRemove:
		return runner.ActionRequest{Kind: runner.ActionRemove, Repo: c.Repo, Ref: c.WorkItem, SpawnRunID: c.SpawnRunID}
	case factory.CleanupRemoveLeftovers:
		return runner.ActionRequest{Kind: runner.ActionRemoveLeftovers}
	case factory.CleanupPrune:
		return runner.ActionRequest{Kind: runner.ActionPrune}
	}
	// The table's CHECK allows no other kind; the runner answers a request of no kind a failure.
	return runner.ActionRequest{}
}
