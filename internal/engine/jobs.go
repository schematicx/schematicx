package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// jobLease is how long a runner holds a job it took. Nothing ends a lease yet; it is stored for the runner that may
// take the job over once one does.
const jobLease = time.Minute

// jobBoard holds the jobs a turn waits on, by id. Its zero value is ready.
type jobBoard struct {
	mu      sync.Mutex
	waiting map[int64]*jobWait
	// added is closed, and replaced, each time a job is added.
	added chan struct{}
}

// jobWait is a turn waiting on its job: the turn's context, which ends when the engine stops the turn, whether a
// runner took the job or the turn withdrew it, and where its last report or a failing store arrives.
type jobWait struct {
	id        int64
	t         turn
	ctx       context.Context
	taken     bool
	withdrawn bool
	ended     chan jobEnd
	once      sync.Once
}

type jobEnd struct {
	end runner.TurnEnd
	err error
}

func (w *jobWait) end(e jobEnd) {
	w.once.Do(func() { w.ended <- e })
}

// untaken reports whether a turn waits on a job no runner took, and gives the channel closed when the next job is
// added.
func (b *jobBoard) untaken() (bool, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.added == nil {
		b.added = make(chan struct{})
	}
	for _, w := range b.waiting {
		if !w.taken && !w.withdrawn {
			return true, b.added
		}
	}
	return false, b.added
}

// take marks the job id taken and returns its wait, or nil when no turn waits on it.
func (b *jobBoard) take(id int64) *jobWait {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.waiting[id]
	if w == nil || w.withdrawn {
		return nil
	}
	w.taken = true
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

// addJob stores a job for t's turn req, whose context is turnCtx, and wakes the runners waiting in TakeJob.
func (r *Engine) addJob(ctx, turnCtx context.Context, t turn, req runner.TurnRequest) (*jobWait, error) {
	request, err := json.Marshal(req)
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
	w := &jobWait{id: id, t: t, ctx: turnCtx, ended: make(chan jobEnd, 1)}
	if b.waiting == nil {
		b.waiting = map[int64]*jobWait{}
	}
	b.waiting[id] = w
	if b.added != nil {
		close(b.added)
	}
	b.added = make(chan struct{})
	return w, nil
}

// TakeJob gives holder the oldest job no runner took, waiting for one of a turn of this engine until ctx ends: the
// job's id and its turn's request, or false when ctx ended first. A job no turn waits on any more, as one left from
// before a restart, is ended instead of given.
func (r *Engine) TakeJob(ctx context.Context, holder string) (int64, runner.TurnRequest, bool, error) {
	for {
		waiting, added := r.jobs.untaken()
		var job factory.Job
		if waiting {
			var err error
			if job, waiting, err = r.Store.TakeJob(context.WithoutCancel(ctx), holder, r.now().Add(jobLease)); err != nil {
				return 0, runner.TurnRequest{}, false, err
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
		if r.jobs.take(job.ID) == nil {
			if err := r.Store.EndJob(context.WithoutCancel(ctx), job.ID); err != nil {
				return 0, runner.TurnRequest{}, false, err
			}
			continue
		}
		var req runner.TurnRequest
		if err := json.Unmarshal(job.Request, &req); err != nil {
			return 0, runner.TurnRequest{}, false, fmt.Errorf("read the turn of job %d: %w", job.ID, err)
		}
		return job.ID, req, true, nil
	}
}

// TurnStopped is closed when the engine stops the turn of job jobID, and is closed already when no turn waits on the
// job.
func (r *Engine) TurnStopped(jobID int64) <-chan struct{} {
	if w := r.jobs.find(jobID); w != nil {
		return w.ctx.Done()
	}
	stopped := make(chan struct{})
	close(stopped)
	return stopped
}

// ReportJob stores report number of job jobID from holder, who took it: outputs as the run's entries, skipping the
// result's End output, session once it is named, and with end, the turn's end, as the job's last report. It answers
// stored, or not stored with expected 0 when report number was stored before, or with the number the job waits for
// when this one comes too early. Stored entries are published on Events.
func (r *Engine) ReportJob(ctx context.Context, holder string, jobID, number int64, outputs []runner.Output,
	session string, end *runner.TurnEnd,
) (stored bool, expected int64, err error) {
	storeCtx := context.WithoutCancel(ctx)
	w := r.jobs.find(jobID)
	if w == nil {
		job, err := r.Store.Job(storeCtx, jobID)
		if err != nil {
			return false, 0, err
		}
		if number <= job.LastReport {
			return false, 0, nil
		}
		return false, 0, fmt.Errorf("report %d of job %d: no turn waits on the job", number, jobID)
	}
	receipt, err := r.storeReport(storeCtx, w, holder, number, outputs, session, end != nil)
	if err != nil {
		w.end(jobEnd{err: err})
		return false, 0, err
	}
	if receipt.Stored && end != nil {
		w.end(jobEnd{end: *end})
	}
	return receipt.Stored, receipt.Expected, nil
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
			return factory.JobReceipt{}, fmt.Errorf("read output of run %d: %w", w.t.runID, err)
		}
		entries = append(entries, e)
	}
	if w.t.session.stored {
		session = ""
	}
	unlock := r.lockRef(w.t.ref)
	defer unlock()
	receipt, err := r.Store.StoreJobReport(ctx, w.id, holder, number, entries, session, last)
	if err != nil || !receipt.Stored {
		return receipt, err
	}
	if session != "" {
		w.t.session.stored = true
	}
	for i, e := range entries {
		e.Seq = receipt.Seqs[i]
		r.Events.Publish(Event{WorkItem: w.t.ref, Seq: e.Seq, Entry: &e, Agent: w.t.agent})
	}
	return receipt, nil
}
