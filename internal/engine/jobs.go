package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

var (
	errLeaseLapsed   = errors.New("the job's lease lapsed")
	errReportRefused = errors.New("a report of the job was refused for good")
)

// DefaultJobLease is how long a runner holds a job it took or extended. runner.DefaultExtendEvery stays well inside it.
const DefaultJobLease = 30 * time.Second

// jobBoard holds the jobs a turn waits on, by id. Its zero value is ready.
type jobBoard struct {
	mu      sync.Mutex
	waiting map[int64]*jobWait
	// added is closed, and replaced, each time a job is added.
	added chan struct{}
}

// jobWait is a turn waiting on its job: whether a runner took the job or the turn withdrew it, where its last report
// or a failing store arrives, and why the turn is to end once it is.
type jobWait struct {
	id        int64
	t         turn
	taken     bool
	withdrawn bool
	// takenCh is closed once a runner took the job, after holder is set.
	takenCh chan struct{}
	holder  string
	ended   chan jobEnd
	once    sync.Once
	// mcpURL holds the run's MCP token, so it is kept here and never in the stored request.
	mcpURL string
	// authorization is the run's key, kept here as mcpURL is.
	authorization string
	// given is the request its runner was given, guarded by mu.
	given *runner.TurnRequest

	// mu is held while the lease is checked, moved or ended and while a report is stored, so no report is stored
	// after the lease lapsed and no lease lapses after the last report.
	mu         sync.Mutex
	leaseUntil time.Time
	lapsed     bool
	lastStored bool
	// detached marks a job left to its runner as the engine shuts down: nothing of it is stored any more.
	detached bool
	// unreturned marks a job a restarted engine took over whose holder has not extended or reported on it since.
	unreturned bool
	// lapsedCh is closed once lapsed is set.
	lapsedCh chan struct{}

	// turnStop is why the turn is to end, once stoppedCh is closed; set once.
	turnStop    *runner.TurnStop
	stoppedCh   chan struct{}
	stoppedOnce sync.Once
}

// jobEnd is how a job ended: its last report's end, a failure of the run, or a failing store.
type jobEnd struct {
	end     runner.TurnEnd
	failure string
	err     error
}

func (w *jobWait) end(e jobEnd) {
	w.once.Do(func() { w.ended <- e })
}

// stop records that the job's turn is to end because of cause, the cause its turn's context was cancelled with.
func (w *jobWait) stop(cause error) {
	w.stoppedOnce.Do(func() {
		w.mu.Lock()
		w.turnStop = turnStopOf(cause)
		w.mu.Unlock()
		close(w.stoppedCh)
	})
}

// heldBy reports whether a runner took the job as holder.
func (w *jobWait) heldBy(holder string) bool {
	select {
	case <-w.takenCh:
		return w.holder == holder
	default:
		return false
	}
}

// stopped is why the job's turn is to end, or nil while it is not.
func (w *jobWait) stopped() *runner.TurnStop {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.turnStop
}

func turnStopOf(cause error) *runner.TurnStop {
	if s, ok := errors.AsType[*stopError](cause); ok {
		return &runner.TurnStop{Cause: runner.StopRequested, Reason: s.reason}
	}
	switch {
	case errors.Is(cause, errTimeLimit):
		return &runner.TurnStop{Cause: runner.StopTimeLimit}
	case errors.Is(cause, errFinished):
		return &runner.TurnStop{Cause: runner.StopFinished}
	}
	return &runner.TurnStop{Cause: runner.StopAbandoned}
}

// nextAdded gives the channel closed when the next job is added.
func (b *jobBoard) nextAdded() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.added == nil {
		b.added = make(chan struct{})
	}
	return b.added
}

// wakeLocked is wake with b.mu held.
func (b *jobBoard) wakeLocked() {
	if b.added != nil {
		close(b.added)
	}
	b.added = make(chan struct{})
}

// wake wakes the runners waiting in TakeJob.
func (b *jobBoard) wake() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wakeLocked()
}

// untaken reports whether a turn of one of the runs runIDs waits on a job no runner took.
func (b *jobBoard) untaken(runIDs []int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.waiting {
		if !w.taken && !w.withdrawn && slices.Contains(runIDs, w.t.runID) {
			return true
		}
	}
	return false
}

// take marks the job id taken by holder until leaseUntil and returns its wait, or nil when no turn waits on it.
func (b *jobBoard) take(id int64, holder string, leaseUntil time.Time) *jobWait {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.waiting[id]
	if w == nil || w.withdrawn {
		return nil
	}
	w.taken = true
	w.holder = holder
	w.leaseUntil = leaseUntil
	close(w.takenCh)
	return w
}

// withdraw marks w withdrawn unless a runner took it, and reports whether it did.
func (b *jobBoard) withdraw(w *jobWait) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if w.taken {
		return false
	}
	w.withdrawn = true
	return true
}

// restore puts w, a job a runner took before the engine restarted, back on the board.
func (b *jobBoard) restore(w *jobWait) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting == nil {
		b.waiting = map[int64]*jobWait{}
	}
	b.waiting[w.id] = w
}

func (b *jobBoard) find(id int64) *jobWait {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waiting[id]
}

func (b *jobBoard) remove(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.waiting, id)
}

// addJob stores a job for t's turn req and wakes the runners waiting in TakeJob.
func (r *Engine) addJob(ctx context.Context, t turn, req runner.TurnRequest) (*jobWait, error) {
	stored := req
	stored.MCPURL, stored.Authorization = "", ""
	request, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("encode the turn of run %d: %w", t.runID, err)
	}
	b := &r.jobs
	// Held while the job is created, so a runner taking it at once finds its wait.
	b.mu.Lock()
	defer b.mu.Unlock()
	id, err := r.Store.CreateJob(ctx, t.runID, request, r.now())
	if err != nil {
		return nil, err
	}
	w := &jobWait{
		id: id, t: t, takenCh: make(chan struct{}), ended: make(chan jobEnd, 1), mcpURL: req.MCPURL,
		authorization: req.Authorization,
		stoppedCh:     make(chan struct{}), lapsedCh: make(chan struct{}),
	}
	if b.waiting == nil {
		b.waiting = map[int64]*jobWait{}
	}
	b.waiting[id] = w
	b.wakeLocked()
	return w, nil
}

// errDetached is the error of a turn left to its runner as the engine shuts down: the runner goes on with it, and the
// restarted engine goes on with its run.
var errDetached = errors.New("the engine shut down; the turn's runner goes on with it")

// waitForJob waits until job's last report arrives, and answers it, or a failure: no runner took the job before the
// turn was stopped, its runner did not extend the lease in time, which ends the job, or a report of its runner was
// refused for good. Once turnCtx, which ends with ctx, ends, its cause is recorded on the job as its stop, for the
// answers to its runner. Once ctx, the engine's, ends while a runner other than ProcessHolder holds the job, also after
// turnCtx ended, that detaches the job, which answers its reports and extensions with factory.ErrJobDetached from then
// on, answers errDetached and leaves the job live, as a killed engine does. A job whose last report was stored first is
// answered as without the shutdown.
func (r *Engine) waitForJob(ctx, turnCtx context.Context, job *jobWait) (jobEnd, string, error) {
	storeCtx := context.WithoutCancel(ctx)
	taken := job.takenCh
	stopped, shutDown := turnCtx.Done(), ctx.Done()
	var lease *time.Timer
	var leaseEnded <-chan time.Time
	defer func() {
		if lease != nil {
			lease.Stop()
		}
	}()
	for {
		select {
		case got := <-job.ended:
			if got.failure != "" {
				return jobEnd{}, got.failure, nil
			}
			return got, "", nil
		case <-taken:
			taken = nil
			lease = time.NewTimer(r.leaseLeft(job))
			leaseEnded = lease.C
		case <-leaseEnded:
			lapsed, err := r.endLapsedLease(storeCtx, job)
			if err != nil {
				return jobEnd{}, "", err
			}
			if lapsed {
				return jobEnd{}, r.lapsedReason(job), nil
			}
			lease.Reset(r.leaseLeft(job))
		case <-job.lapsedCh:
			return jobEnd{}, r.lapsedReason(job), nil
		case <-stopped:
			stopped = nil
			if ctx.Err() != nil {
				// The shutdown's own case decides whether the turn is stopped or left to its runner.
				continue
			}
			job.stop(context.Cause(turnCtx))
			if r.jobs.withdraw(job) {
				return r.endWithdrawn(storeCtx, job)
			}
		case <-shutDown:
			stopped, shutDown = nil, nil
			if r.jobs.withdraw(job) {
				return r.endWithdrawn(storeCtx, job)
			}
			if job.holder == r.ProcessHolder {
				job.stop(context.Cause(turnCtx))
				continue
			}
			if r.beforeDetach != nil {
				r.beforeDetach()
			}
			if job.detach() {
				return jobEnd{}, "", errDetached
			}
			// The last report was stored before the job could be detached, so its end is the run's.
			taken, leaseEnded = nil, nil
		}
	}
}

// detach marks w detached and reports true, or false when its last report was stored first.
func (w *jobWait) detach() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastStored {
		return false
	}
	w.detached = true
	return true
}

// endWithdrawn ends w's job, which was withdrawn before a runner took it, and answers as waitForJob does.
func (r *Engine) endWithdrawn(ctx context.Context, w *jobWait) (jobEnd, string, error) {
	if err := r.Store.EndJob(ctx, w.id); err != nil {
		return jobEnd{}, "", err
	}
	return jobEnd{}, "no runner took the turn before it was stopped", nil
}

// lapsedReason stops w's turn, so its holder's open extension answers the stop, and gives the run's failure.
func (r *Engine) lapsedReason(w *jobWait) string {
	w.stop(errLeaseLapsed)
	w.mu.Lock()
	unreturned := w.unreturned
	w.mu.Unlock()
	if unreturned {
		return RunnerLostReason
	}
	return fmt.Sprintf("runner %s did not extend its job in time", w.holder)
}

func (r *Engine) leaseLeft(w *jobWait) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leaseUntil.Sub(r.now())
}

// endLapsedLease ends w's job and reports true when its lease has passed and its last report was not stored.
func (r *Engine) endLapsedLease(ctx context.Context, w *jobWait) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastStored || r.now().Before(w.leaseUntil) {
		return false, nil
	}
	return true, r.lapse(ctx, w)
}

// lapse ends w's job as one whose lease passed. w.mu is held.
func (r *Engine) lapse(ctx context.Context, w *jobWait) error {
	if !w.lapsed {
		w.lapsed = true
		close(w.lapsedCh)
	}
	return r.Store.EndJob(ctx, w.id)
}

func (r *Engine) jobLease() time.Duration {
	if r.JobLease <= 0 {
		return DefaultJobLease
	}
	return r.JobLease
}

// extendWait is how long ExtendJob waits for a stop: a third of the lease, as often as a runner extends it.
func (r *Engine) extendWait() time.Duration {
	return r.jobLease() / 3
}

// TakeJob gives holder the oldest job no runner took of a run holding a place on holder, waiting for one of a turn of
// this engine until ctx ends: the job's id and its turn's request, or false when ctx ended first. The holder holds the job for the engine's JobLease
// unless it extends it with ExtendJob. A job no turn waits on any more is ended instead of given, and so is one whose
// provider holder announced unavailable after its run took a place there, failing the run with holder's reason. A job
// claimed as ctx ended is given back.
func (r *Engine) TakeJob(ctx context.Context, holder string) (int64, runner.TurnRequest, bool, error) {
	for {
		// Taken before the runs, so a job added for a run that gets a place after runsOn still wakes this loop.
		added := r.jobs.nextAdded()
		runIDs := r.runsOn(holder)
		if r.afterRunsOn != nil {
			r.afterRunsOn()
		}
		waiting := r.jobs.untaken(runIDs)
		var job factory.Job
		if waiting {
			var err error
			job, waiting, err = r.Store.TakeJob(context.WithoutCancel(ctx), holder, runIDs, r.now().Add(r.jobLease()))
			if err != nil {
				return 0, runner.TurnRequest{}, false, err
			}
			if waiting && ctx.Err() != nil {
				return 0, runner.TurnRequest{}, false, r.giveBackJob(ctx, job.ID, holder)
			}
		}
		if !waiting {
			select {
			case <-added:
				continue
			case <-ctx.Done():
				return 0, runner.TurnRequest{}, false, nil
			}
		}
		w := r.jobs.take(job.ID, holder, job.LeaseUntil)
		if w == nil {
			if err := r.Store.EndJob(context.WithoutCancel(ctx), job.ID); err != nil {
				return 0, runner.TurnRequest{}, false, err
			}
			continue
		}
		var req runner.TurnRequest
		if err := json.Unmarshal(job.Request, &req); err != nil {
			w.end(jobEnd{end: runner.TurnEnd{StartFailure: "Could not read the turn's request: " + err.Error()}})
			if err := r.Store.EndJob(context.WithoutCancel(ctx), job.ID); err != nil {
				return 0, runner.TurnRequest{}, false, err
			}
			continue
		}
		if reason := r.cannotRun(holder, req.Provider); reason != "" {
			if err := r.Store.EndJob(context.WithoutCancel(ctx), job.ID); err != nil {
				return 0, runner.TurnRequest{}, false, err
			}
			w.end(jobEnd{failure: reason})
			continue
		}
		req.MCPURL, req.Authorization = w.mcpURL, w.authorization
		req.TimeLimit = r.turnLimit(w.t.runID, req.TimeLimit)
		w.mu.Lock()
		w.given = &req
		w.mu.Unlock()
		return job.ID, req, true, nil
	}
}

// giveBackJob gives back job jobID, which holder took for a take that ended before it was given, so that it is not
// held for no one until its lease passes.
func (r *Engine) giveBackJob(ctx context.Context, jobID int64, holder string) error {
	if err := r.Store.UntakeJob(context.WithoutCancel(ctx), jobID, holder); err != nil {
		return err
	}
	r.jobs.wake()
	return nil
}

// RetakeJob gives holder job jobID again, which it took, with its lease moved to JobLease from now, or false when
// holder does not hold the job, the job has ended or its lease has passed. A job whose provider holder has since
// announced unavailable is ended instead, failing the run with holder's reason.
func (r *Engine) RetakeJob(ctx context.Context, holder string, jobID int64) (runner.TurnRequest, bool, error) {
	w := r.jobs.find(jobID)
	if w == nil || !w.heldBy(holder) {
		return runner.TurnRequest{}, false, nil
	}
	w.mu.Lock()
	given := w.given
	w.mu.Unlock()
	if given == nil {
		return runner.TurnRequest{}, false, nil
	}
	if reason := r.cannotRun(holder, given.Provider); reason != "" {
		if err := r.Store.EndJob(context.WithoutCancel(ctx), jobID); err != nil {
			return runner.TurnRequest{}, false, err
		}
		w.end(jobEnd{failure: reason})
		return runner.TurnRequest{}, false, nil
	}
	if _, ok, err := r.extendLease(ctx, w); err != nil || !ok {
		return runner.TurnRequest{}, false, err
	}
	req := *given
	req.TimeLimit = r.turnLimit(w.t.runID, req.TimeLimit)
	return req, true, nil
}

// turnLimit is limit, or less when run runID's time limit ends sooner, so a runner that counts a turn's limit from its
// take stops it at the run's deadline also while this engine is away. It ends an extension's wait after the deadline,
// so while the engine is up its own stop reaches the runner first and the run fails with the time limit's reason.
func (r *Engine) turnLimit(runID int64, limit time.Duration) time.Duration {
	deadline, ok := r.runDeadline(runID)
	if !ok {
		return limit
	}
	return min(limit, max(time.Until(deadline), 0)+r.extendWait())
}

// ExtendJob moves the end of holder's lease on job jobID to JobLease from now and answers it, or false when holder
// does not hold the job, the job has ended or its lease has passed. It then waits until the job's turn is stopped, a
// third of JobLease has passed or ctx ends, and answers the stop, if there is one, with the lease.
func (r *Engine) ExtendJob(ctx context.Context, holder string, jobID int64) (time.Time, bool, *runner.TurnStop, error) {
	w := r.jobs.find(jobID)
	if w == nil {
		return time.Time{}, false, nil, nil
	}
	select {
	case <-w.takenCh:
	default:
		return time.Time{}, false, nil, nil
	}
	if w.holder != holder {
		return time.Time{}, false, nil, nil
	}
	until, ok, err := r.extendLease(ctx, w)
	if err != nil || !ok {
		return time.Time{}, false, nil, err
	}
	wait := time.NewTimer(r.extendWait())
	defer wait.Stop()
	select {
	case <-w.stoppedCh:
	case <-wait.C:
	case <-ctx.Done():
	}
	return until, true, w.stopped(), nil
}

func (r *Engine) extendLease(ctx context.Context, w *jobWait) (time.Time, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.detached {
		return time.Time{}, false, fmt.Errorf("extend job %d: %w", w.id, factory.ErrJobDetached)
	}
	now := r.now()
	if w.lapsed || w.lastStored || !now.Before(w.leaseUntil) {
		return time.Time{}, false, nil
	}
	until := now.Add(r.jobLease())
	ok, err := r.Store.ExtendJobLease(context.WithoutCancel(ctx), w.id, w.holder, until)
	if err != nil || !ok {
		return time.Time{}, false, err
	}
	w.leaseUntil = until
	w.unreturned = false
	return until, true, nil
}

// ReportJob stores report number of job jobID from holder, who took it: outputs as the run's entries, skipping the
// result's End output, session once it is named, and with end, the turn's end, as the job's last report. It answers
// stored, or not stored with expected 0 when report number was stored before, or with the number the job waits for
// when this one comes too early, and the turn's stop once it is to end. A new report from a runner that is not the
// job's holder, or on a job that has ended, as one whose lease lapsed, answers factory.ErrJobRefused. So does a report
// whose outputs cannot be read; when such a refusal is the holder's, while the job is going, it ends the job and fails
// the run with the refusal as its reason. Stored entries are published on Events.
func (r *Engine) ReportJob(ctx context.Context, holder string, jobID, number int64, outputs []runner.Output,
	session string, end *runner.TurnEnd,
) (stored bool, expected int64, stop *runner.TurnStop, err error) {
	storeCtx := context.WithoutCancel(ctx)
	w := r.jobs.find(jobID)
	if w == nil {
		job, err := r.Store.Job(storeCtx, jobID)
		if err != nil {
			return false, 0, nil, err
		}
		if job.Holder == holder && number <= job.LastReport {
			return false, 0, nil, nil
		}
		return false, 0, nil, fmt.Errorf("report %d of job %d: %w: no turn waits on the job", number, jobID,
			factory.ErrJobRefused)
	}
	receipt, err := r.storeReport(storeCtx, w, holder, number, outputs, session, end != nil)
	if errors.Is(err, factory.ErrJobRefused) {
		if w.heldBy(holder) {
			if err := r.refuseForGood(storeCtx, w, err); err != nil {
				return false, 0, nil, err
			}
		}
		return false, 0, nil, err
	}
	if errors.Is(err, factory.ErrJobDetached) {
		return false, 0, nil, err
	}
	if err != nil {
		w.end(jobEnd{err: err})
		return false, 0, nil, err
	}
	if receipt.Stored && end != nil {
		w.end(jobEnd{end: *end})
	}
	return receipt.Stored, receipt.Expected, w.stopped(), nil
}

func (r *Engine) storeReport(ctx context.Context, w *jobWait, holder string, number int64, outputs []runner.Output,
	session string, last bool,
) (factory.JobReceipt, error) {
	entries := make([]factory.Entry, 0, len(outputs))
	for _, o := range outputs {
		if o.Kind == runner.End {
			continue
		}
		e, err := OutputEntry(o)
		if err != nil {
			return factory.JobReceipt{}, fmt.Errorf("report %d: %w: read output of run %d: %w", number,
				factory.ErrJobRefused, w.t.runID, err)
		}
		entries = append(entries, e)
	}
	unlock := r.lockRef(w.t.ref)
	defer unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.detached {
		return factory.JobReceipt{}, fmt.Errorf("report %d of job %d: %w", number, w.id, factory.ErrJobDetached)
	}
	if w.t.session.stored {
		session = ""
	}
	// The lease timer may not have run yet; ending the job here lets the store confirm repeats and refuse new reports.
	if !w.lastStored && !w.leaseUntil.IsZero() && !r.now().Before(w.leaseUntil) {
		if err := r.lapse(ctx, w); err != nil {
			return factory.JobReceipt{}, err
		}
	}
	receipt, err := r.Store.StoreJobReport(ctx, w.id, holder, number, entries, session, last)
	if err != nil {
		return receipt, err
	}
	if !w.lapsed {
		w.unreturned = false
	}
	if !receipt.Stored {
		return receipt, nil
	}
	if last {
		w.lastStored = true
	}
	if session != "" {
		w.t.session.stored = true
	}
	for i, e := range receipt.Entries {
		if receipt.Seqs[i] == 0 {
			continue
		}
		r.Events.Publish(Event{WorkItem: w.t.ref, Seq: receipt.Seqs[i], Entry: &e, Agent: w.t.agent})
	}
	return receipt, nil
}

// refuseForGood ends w's going job and fails its run with refusal, the refusal of a report of its holder, as the
// reason. A job whose lease lapsed or whose last report was stored keeps the end it has.
func (r *Engine) refuseForGood(ctx context.Context, w *jobWait, refusal error) error {
	w.mu.Lock()
	if w.lapsed || w.lastStored || w.detached {
		w.mu.Unlock()
		return nil
	}
	err := r.Store.EndJob(ctx, w.id)
	w.mu.Unlock()
	if err != nil {
		w.end(jobEnd{err: err})
		return err
	}
	w.end(jobEnd{failure: fmt.Sprintf("runner %s's report was refused: %v", w.holder, refusal)})
	w.stop(errReportRefused)
	return nil
}
