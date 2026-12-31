package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// DefaultActionLimit is how long an action's runner has to answer it when Engine.ActionLimit is zero, except for the
// actions longRunning names, which have DefaultTimeLimit.
const DefaultActionLimit = 10 * time.Minute

// readOnlyTries is how often act asks a read-only action that is not answered in time.
const readOnlyTries = 2

// ErrOutcomeUnknown is the error of a changing action whose runner did not answer in time.
var ErrOutcomeUnknown = errors.New("no answer came in time, so the action may or may not have been carried out")

var (
	errRunEnded = errors.New("the run has ended")
	errNoAnswer = errors.New("no runner answered the action in time")
)

// readOnly reports whether an action of kind only reads, so asking it again changes nothing.
func readOnly(kind runner.ActionKind) bool {
	switch kind {
	case runner.ActionExists, runner.ActionHead, runner.ActionHasChanges, runner.ActionPushFacts, runner.ActionDiff,
		runner.ActionDiffStat, runner.ActionMergedSubtasks, runner.ActionFindBranch, runner.ActionOnBranchWithPrefix,
		runner.ActionMeasureMerged, runner.ActionSummarize, runner.ActionMergedSpawnLeft, runner.ActionWaitClone:
		return true
	case runner.ActionPrepareTmp, runner.ActionReleaseTmp, runner.ActionRemoveLeftovers, runner.ActionPrepare,
		runner.ActionDiscard, runner.ActionRelease, runner.ActionRemove, runner.ActionPrune, runner.ActionHandOver,
		runner.ActionPushed, runner.ActionMergeSpawn, runner.ActionPrepareDesignFolder, runner.ActionSaveDesignFile:
		return false
	}
	return false
}

// usedAfterEnd reports whether an action of kind is asked for a work item whose run may have ended, as measuring a
// merged PR is, so act takes it for an ended run.
func usedAfterEnd(kind runner.ActionKind) bool {
	return kind == runner.ActionMeasureMerged
}

// actionBoard holds the actions waiting for their answers, by job id, and one queue per work item ref, so a work
// item's actions are asked one at a time in the order asked. Its zero value is ready.
type actionBoard struct {
	mu      sync.Mutex
	waiting map[int64]*actionWait
	// changed is closed, and replaced, each time an action is added or where actions go may have changed.
	changed chan struct{}
	queues  map[string]chan struct{}
}

// actionWait is an action waiting for its answer. req keeps what the stored request leaves out.
type actionWait struct {
	id       int64
	ref      string
	req      runner.ActionRequest
	deadline time.Time
	// taken is guarded by the board's mu.
	taken bool

	// mu is held while the action is taken, answered or closed, so no answer is stored once it closed.
	mu     sync.Mutex
	holder string
	closed bool
	answer runner.ActionAnswer
	// answered is closed once answer is set, and reported once its holder answered, also after it was closed.
	answered chan struct{}
	reported chan struct{}
}

func (b *actionBoard) nextChange() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.changed == nil {
		b.changed = make(chan struct{})
	}
	return b.changed
}

// notify wakes the runners waiting in TakeAction.
func (b *actionBoard) notify() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notifyLocked()
}

func (b *actionBoard) notifyLocked() {
	if b.changed != nil {
		close(b.changed)
	}
	b.changed = make(chan struct{})
}

// lockRef waits until ref's earlier actions have ended, or ctx ends, and returns the release of ref's queue.
func (b *actionBoard) lockRef(ctx context.Context, ref string) (func(), error) {
	b.mu.Lock()
	if b.queues == nil {
		b.queues = map[string]chan struct{}{}
	}
	q, ok := b.queues[ref]
	if !ok {
		q = make(chan struct{}, 1)
		b.queues[ref] = q
	}
	b.mu.Unlock()
	// Senders blocked on a channel are let through in the order they came, which keeps the actions in order.
	select {
	case q <- struct{}{}:
		return func() { <-q }, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// add stores w's job with create, w waiting on it, and wakes the runners.
func (b *actionBoard) add(w *actionWait, create func() (int64, error)) error {
	// Held while the job is created, so a runner taking it at once finds its wait.
	b.mu.Lock()
	defer b.mu.Unlock()
	id, err := create()
	if err != nil {
		return err
	}
	w.id = id
	if b.waiting == nil {
		b.waiting = map[int64]*actionWait{}
	}
	b.waiting[id] = w
	b.notifyLocked()
	return nil
}

// untakenRefs are the refs of the actions no runner took.
func (b *actionBoard) untakenRefs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var refs []string
	for _, w := range b.waiting {
		if !w.taken {
			refs = append(refs, w.ref)
		}
	}
	return refs
}

// take marks the action id taken by holder and returns its wait, or nil when no open action waits on it.
func (b *actionBoard) take(id int64, holder string) *actionWait {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.waiting[id]
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.taken = true
	w.holder = holder
	return w
}

// wasTaken reports whether a runner took w.
func (b *actionBoard) wasTaken(w *actionWait) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return w.taken
}

func (b *actionBoard) find(id int64) *actionWait {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waiting[id]
}

func (b *actionBoard) remove(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.waiting, id)
}

// longRunning reports whether an action of kind runs what may take as long as a turn: a repo's pre-push hook
// (HandOver), a clone (Prepare) or a merge's commit hooks (MergeSpawn).
func longRunning(kind runner.ActionKind) bool {
	return kind == runner.ActionHandOver || kind == runner.ActionPrepare || kind == runner.ActionMergeSpawn
}

func (r *Engine) actionLimit(kind runner.ActionKind) time.Duration {
	switch {
	case r.ActionLimit > 0:
		return r.ActionLimit
	case longRunning(kind):
		return DefaultTimeLimit
	}
	return DefaultActionLimit
}

// act has the runner holding the work item ref's folder carry out req for run runID and answers what it answered,
// after ref's earlier actions and the clean-ups of ref going ended, except a WaitClone, which waits for neither. When
// ctx ends after a runner took req, act answers at once, but ref's next action waits until that runner answered or
// req's deadline passed, as it may still be at work. It refuses with errRunEnded once the run has ended, except for the read-only MeasureMerged, which is asked
// after a work item's end with its latest run (usedAfterEnd). An action not answered by its deadline, its limit
// (actionLimit) after it was asked, or ctx's deadline or the running run's time limit when that comes sooner, is
// ended; a read-only one is asked once more, and a changing one answers ErrOutcomeUnknown, as it may have been carried
// out.
func (r *Engine) act(ctx context.Context, ref string, runID int64, req runner.ActionRequest) (runner.ActionAnswer,
	error,
) {
	return r.actOnTurn(ctx, ref, runID, req, func(*runner.ActionRequest) {})
}

// actOnTurn is act, with onTurn filling in req once it is req's turn, before its first try: what expires, such as a key,
// must not start running while req waits for ref's earlier actions, a wait with no limit of its own.
func (r *Engine) actOnTurn(ctx context.Context, ref string, runID int64, req runner.ActionRequest,
	onTurn func(req *runner.ActionRequest),
) (runner.ActionAnswer, error) {
	if r.afterActionAsked != nil {
		r.afterActionAsked(ref)
	}
	release := func() {}
	var err error
	// A clone wait touches no folder of ref, so one stopped while a runner still waits holds back none of ref's actions.
	if req.Kind != runner.ActionWaitClone {
		if release, err = r.lockAfterCleanups(ctx, ref); err != nil {
			return runner.ActionAnswer{}, fmt.Errorf("%s action of %s: %w", req.Kind, ref, err)
		}
	}
	var running <-chan struct{}
	defer func() {
		if running == nil {
			release()
			return
		}
		go func() {
			<-running
			release()
		}()
	}()
	onTurn(&req)
	tries := 1
	if readOnly(req.Kind) {
		tries = readOnlyTries
	}
	for range tries {
		var answer runner.ActionAnswer
		var answered bool
		answer, answered, running, err = r.actOnce(ctx, ref, runID, req)
		if err != nil {
			return runner.ActionAnswer{}, fmt.Errorf("%s action of %s: %w", req.Kind, ref, err)
		}
		if answered {
			return answer, nil
		}
		r.logger().Warn("an action was not answered in time", "work_item", ref, "run", runID, "action", req.Kind)
	}
	if readOnly(req.Kind) {
		return runner.ActionAnswer{}, fmt.Errorf("%s action of %s: %w", req.Kind, ref, errNoAnswer)
	}
	return runner.ActionAnswer{}, fmt.Errorf("%s action of %s: %w", req.Kind, ref, ErrOutcomeUnknown)
}

// lockAfterCleanups takes ref's queue once no clean-up of ref is going, and returns its release. A clean-up takes the
// queue too, so the queue is never held while waiting for one.
func (r *Engine) lockAfterCleanups(ctx context.Context, ref string) (func(), error) {
	for {
		if err := r.cleanups.waitRef(ctx, ref); err != nil {
			return nil, err
		}
		release, err := r.actions.lockRef(ctx, ref)
		if err != nil {
			return nil, err
		}
		if !r.cleanups.busy(ref) {
			return release, nil
		}
		release()
	}
}

// actOnce asks req once, as ask does, unless run runID has ended.
func (r *Engine) actOnce(ctx context.Context, ref string, runID int64, req runner.ActionRequest) (
	runner.ActionAnswer, bool, <-chan struct{}, error,
) {
	ended, err := r.Store.RunEnded(ctx, runID)
	if err != nil {
		return runner.ActionAnswer{}, false, nil, err
	}
	if ended && !usedAfterEnd(req.Kind) {
		return runner.ActionAnswer{}, false, nil, fmt.Errorf("run %d: %w", runID, errRunEnded)
	}
	return r.ask(ctx, ref, runID, req)
}

// ask stores req as an action of run runID, 0 for none, on the work item ref and waits for its answer until its
// deadline or ctx ends, then ends its job. It reports whether the action was answered. When ctx ended before the
// deadline after a runner took the action, it also answers running, closed once that runner answered or the action's
// deadline passed.
func (r *Engine) ask(ctx context.Context, ref string, runID int64, req runner.ActionRequest) (
	answer runner.ActionAnswer, answered bool, running <-chan struct{}, err error,
) {
	stored := req
	// The runner is handed the request from memory, so a key for origin is never stored, nor is a design
	// file's content or a summary's prompt with its diff, which would grow the database by up to their size each time.
	stored.Folder.Authorization = ""
	stored.Merge.Authorization = ""
	stored.HandOver.Authorization = ""
	stored.Measure.Authorization = ""
	stored.Content = nil
	stored.Summary.Prompt = nil
	request, err := json.Marshal(stored)
	if err != nil {
		return runner.ActionAnswer{}, false, nil, fmt.Errorf("encode the action: %w", err)
	}
	until := time.Now().Add(r.actionLimit(req.Kind))
	// The runner stops the action at its deadline, so a run's time limit also stops the git it started, also when an
	// agent's tool asks for it on a context that carries no deadline.
	ctxUntil, ctxEnds := ctx.Deadline()
	if ctxEnds && ctxUntil.Before(until) {
		until = ctxUntil
	}
	if at, ok := r.runDeadline(runID); ok && at.Before(until) {
		until = at
	}
	limit := time.Until(until)
	untilCtxEnds := ctxEnds && !ctxUntil.After(until)
	asked := r.now()
	// The store keeps the deadline to the millisecond, so a whole millisecond lets the store, the runner's time limit and
	// AnswerAction refuse a late answer at the same instant.
	deadline := asked.Add(limit).Truncate(time.Millisecond)
	limit = deadline.Sub(asked)
	w := &actionWait{
		ref: ref, req: req, deadline: deadline, answered: make(chan struct{}), reported: make(chan struct{}),
	}
	if err := r.actions.add(w, func() (int64, error) {
		return r.Store.CreateActionJob(ctx, runID, ref, request, w.deadline, r.now())
	}); err != nil {
		return runner.ActionAnswer{}, false, nil, err
	}
	newTimer := time.NewTimer
	if r.actionTimer != nil {
		newTimer = func(d time.Duration) *time.Timer { return r.actionTimer(req.Kind, d) }
	}
	timer := newTimer(limit)
	defer func() {
		if running == nil {
			timer.Stop()
			r.actions.remove(w.id)
		}
	}()
	expired := false
	select {
	case <-w.answered:
		return w.answer, true, nil, nil
	case <-timer.C:
		expired = true
		// Cut to the millisecond, the timer can fire just before ctx's deadline; the caller needs ctx's cause.
		if untilCtxEnds {
			<-ctx.Done()
		}
	case <-ctx.Done():
	}
	answer, answered, err = r.closeAction(context.WithoutCancel(ctx), w)
	if err != nil || answered {
		return answer, answered, nil, err
	}
	if ctx.Err() == nil {
		return runner.ActionAnswer{}, false, nil, nil
	}
	if !r.actions.wasTaken(w) {
		return runner.ActionAnswer{}, false, nil, context.Cause(ctx)
	}
	// A fired timer never fires again, and past the deadline no answer is taken, so nothing is left to wait for.
	if !expired {
		running = r.untilReported(w, timer)
	}
	if readOnly(req.Kind) {
		return runner.ActionAnswer{}, false, running, context.Cause(ctx)
	}
	// A changing action a runner took may be carried out after all, which its caller must be told.
	return runner.ActionAnswer{}, false, running, fmt.Errorf("%w: %w", ErrOutcomeUnknown, context.Cause(ctx))
}

// untilReported is closed once w's holder answered w or timer, set to w's deadline, fired. w waits on its job until
// then, so the holder's late answer finds it.
func (r *Engine) untilReported(w *actionWait, timer *time.Timer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.actions.remove(w.id)
		defer timer.Stop()
		select {
		case <-w.reported:
		case <-timer.C:
		}
	}()
	return done
}

// closeAction ends w's job unless it was answered, so no answer is taken after, and answers the answer when it was.
func (r *Engine) closeAction(ctx context.Context, w *actionWait) (runner.ActionAnswer, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.answer, true, nil
	}
	w.closed = true
	return runner.ActionAnswer{}, false, r.Store.EndJob(ctx, w.id)
}

// actionHolder is the runner an action of ref goes to: the one where a run of ref last took a place, which has its
// folder, or else the announced runner with the most places, one that is not draining before one that is, the first
// by name among equal ones; "" without any.
func (r *Engine) actionHolder(ref string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if holder, ok := r.refHolders[ref]; ok {
		return holder
	}
	var holder string
	var best *runnerPlaces
	for name, p := range r.runners {
		if best == nil {
			holder, best = name, p
			continue
		}
		if best.draining != p.draining {
			if best.draining {
				holder, best = name, p
			}
			continue
		}
		if p.offered > best.offered || (p.offered == best.offered && name < holder) {
			holder, best = name, p
		}
	}
	return holder
}

// TakeAction gives holder the oldest action no runner took of a work item whose actions go to holder, waiting for
// one until ctx ends: its job's id and its request, with the time left until its deadline as its TimeLimit, or false
// when ctx ended first. An action no one waits on any more is ended instead of given, and one claimed as ctx ended is
// given back.
func (r *Engine) TakeAction(ctx context.Context, holder string) (int64, runner.ActionRequest, bool, error) {
	for {
		changed := r.actions.nextChange()
		var refs []string
		for _, ref := range r.actions.untakenRefs() {
			if h := r.actionHolder(ref); h != "" && h == holder {
				refs = append(refs, ref)
			}
		}
		if len(refs) > 0 {
			job, ok, err := r.Store.TakeActionJob(context.WithoutCancel(ctx), holder, refs)
			if err != nil {
				return 0, runner.ActionRequest{}, false, err
			}
			if ok && ctx.Err() != nil {
				// Given back, so an action claimed as its take ended is not waited on for no one until its deadline.
				if err := r.Store.UntakeJob(context.WithoutCancel(ctx), job.ID, holder); err != nil {
					return 0, runner.ActionRequest{}, false, err
				}
				r.actions.notify()
				return 0, runner.ActionRequest{}, false, nil
			}
			if ok {
				w := r.actions.take(job.ID, holder)
				left := time.Duration(0)
				if w != nil {
					left = w.deadline.Sub(r.now())
				}
				if left <= 0 {
					if err := r.Store.EndJob(context.WithoutCancel(ctx), job.ID); err != nil {
						return 0, runner.ActionRequest{}, false, err
					}
					continue
				}
				req := w.req
				req.TimeLimit = left
				return job.ID, req, true, nil
			}
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return 0, runner.ActionRequest{}, false, nil
		}
	}
}

// RetakeAction gives holder action jobID again, which it took, with the time left until its deadline as its
// TimeLimit, or false when holder did not take it, the action has ended or its deadline passed.
func (r *Engine) RetakeAction(_ context.Context, holder string, jobID int64) (runner.ActionRequest, bool, error) {
	w := r.actions.find(jobID)
	if w == nil {
		return runner.ActionRequest{}, false, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	left := w.deadline.Sub(r.now())
	if w.holder != holder || w.closed || left <= 0 {
		return runner.ActionRequest{}, false, nil
	}
	req := w.req
	req.TimeLimit = left
	return req, true, nil
}

// AnswerAction stores answer as the answer of the action jobID that holder took, ends it and hands the answer to the
// action's caller. An answer from a runner that did not take the action, or to an action that has ended or whose
// deadline passed, answers factory.ErrJobRefused and stores nothing.
func (r *Engine) AnswerAction(ctx context.Context, holder string, jobID int64, answer runner.ActionAnswer) error {
	w := r.actions.find(jobID)
	if w == nil {
		return fmt.Errorf("answer action %d: %w: no one waits on the action", jobID, factory.ErrJobRefused)
	}
	stored := answer
	// The caller is handed the answer from memory; a whole diff kept for good would only grow the database.
	stored.Bytes = nil
	encoded, err := json.Marshal(stored)
	if err != nil {
		return fmt.Errorf("encode the answer of action %d: %w", jobID, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.holder == "" || w.holder != holder {
		return fmt.Errorf("answer action %d: %w: held by %q, not %q", jobID, factory.ErrJobRefused, w.holder, holder)
	}
	select {
	case <-w.reported:
	default:
		close(w.reported)
	}
	switch {
	case w.closed:
		return fmt.Errorf("answer action %d: %w: the action has ended", jobID, factory.ErrJobRefused)
	case !r.now().Before(w.deadline):
		return fmt.Errorf("answer action %d: %w: its deadline passed", jobID, factory.ErrJobRefused)
	}
	if err := r.Store.AnswerActionJob(context.WithoutCancel(ctx), jobID, holder, encoded, r.now()); err != nil {
		return err
	}
	w.answer = answer
	w.closed = true
	close(w.answered)
	return nil
}
