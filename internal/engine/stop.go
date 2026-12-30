package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// ErrNotRunning is StopRun's answer for a run whose agent is not running in this engine, or is already being stopped.
var ErrNotRunning = errors.New("the run is not running")

// ErrEndedFirst is StopRun's answer for a run that ended some other way, such as its agent's finish, before the stop
// took hold.
var ErrEndedFirst = errors.New("the run ended before it could be stopped")

// stopError is the cause a stopped run's context is cancelled with.
type stopError struct{ reason string }

func (s *stopError) Error() string { return "stopped: " + s.reason }

// runStop stops one running run: stop cancels its agent's context, and ended is closed once the run has ended, with
// failedWith set to the reason it was stored failed with, "" when it was not, and endErr to the store's error when the
// run's end could not be stored.
type runStop struct {
	stop       context.CancelCauseFunc
	deadline   time.Time
	ended      chan struct{}
	failedWith string
	endErr     error
	stopping   bool
	// agentDone marks a run whose agent has ended while its end is not stored yet: a late tool call is refused.
	agentDone bool
	// calls counts the tool calls admitted before the agent ended that have not returned yet.
	calls sync.WaitGroup
	// agentExited marks a run kept stoppable only so its end can still be stored: its agent's turn is over.
	agentExited bool
	// reason and history are the stop's, once stopping.
	reason  string
	history *factory.HistoryEntry
}

// StopRun stops the agent of run runID, killing its processes; the run ends as failed with reason, its worktree is
// removed as a failed run's is, and it can then be retried. It waits until the run has ended or ctx is done. A run
// that is not running answers ErrNotRunning, and one that ended otherwise before the stop took hold ErrEndedFirst. A
// run whose end the store refused answers the store's error and stays stoppable, so a later StopRun can end it.
// history, when not nil, is added to the work item's history in the same change that ends the run failed with reason,
// and with nothing else.
func (r *Engine) StopRun(ctx context.Context, runID int64, reason string, history *factory.HistoryEntry) error {
	r.mu.Lock()
	s, ok := r.stops[runID]
	if ok && s.stopping {
		ok = false
	}
	if ok {
		s.stopping, s.reason, s.history = true, reason, history
	}
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("stop run %d: %w", runID, ErrNotRunning)
	}
	s.stop(&stopError{reason: reason})
	select {
	case <-s.ended:
		if s.endErr != nil {
			return fmt.Errorf("stop run %d: %w", runID, s.endErr)
		}
		if s.failedWith != reason {
			return fmt.Errorf("stop run %d: %w", runID, ErrEndedFirst)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop run %d: %w", runID, context.Cause(ctx))
	}
}

// ActiveRuns answers the runs whose agent this engine has started and not yet seen end, including a run its agent
// parked with ask_person or ended with finish while its claude has not exited. It leaves out a run kept stoppable
// only so a failed end can still be stored, as its agent's turn is over; the store still counts it as running.
func (r *Engine) ActiveRuns() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]int64, 0, len(r.stops))
	for id, s := range r.stops {
		if !s.agentExited {
			ids = append(ids, id)
		}
	}
	return ids
}

// stoppable makes run runID, whose time limit ends at deadline, stoppable through stop until forgetStop.
func (r *Engine) stoppable(runID int64, stop context.CancelCauseFunc, deadline time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stops == nil {
		r.stops = map[int64]*runStop{}
	}
	r.stops[runID] = &runStop{stop: stop, deadline: deadline, ended: make(chan struct{})}
}

// runDeadline answers when the time limit of run runID, whose agent is running in this engine, ends.
func (r *Engine) runDeadline(runID int64) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stops[runID]
	if !ok || s.deadline.IsZero() {
		return time.Time{}, false
	}
	return s.deadline, true
}

// setRunDeadline makes deadline the end of the time limit of run runID, whose agent is running in this engine; the
// zero time leaves its actions to their own limits.
func (r *Engine) setRunDeadline(runID int64, deadline time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.stops[runID]; ok {
		s.deadline = deadline
	}
}

// agentEnded drops the time limit of run runID, whose agent has ended: what the engine asks for the run after that,
// such as its clean-ups, gets an action's own limit and is not cut short by the run's. The run's tools refuse calls
// from then on, so a late one starts nothing under that longer limit, and it returns once the calls admitted before
// have returned. A folder or git action a runner already took can still finish after that, in the work item's queue.
func (r *Engine) agentEnded(runID int64) {
	r.mu.Lock()
	s, ok := r.stops[runID]
	if ok {
		s.deadline = time.Time{}
		s.agentDone = true
	}
	r.mu.Unlock()
	if ok {
		if r.beforeCallsWait != nil {
			r.beforeCallsWait()
		}
		s.calls.Wait()
	}
}

// admitCall admits a tool call of run runID and answers the func to call when it returns, or false once the run's
// agent, still being ended in this engine, has ended.
func (r *Engine) admitCall(runID int64) (func(), bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stops[runID]
	if !ok {
		return func() {}, true
	}
	if s.agentDone || s.agentExited {
		return nil, false
	}
	s.calls.Add(1)
	return s.calls.Done, true
}

// forgetStop tells a StopRun waiting on run runID that it has ended: stored failed with failedWith unless that is "",
// or not stored at all when endErr is not nil. A run not stored is still running with no agent left to end it, so it
// stays stoppable: a later StopRun stores it failed with that stop's reason through endFailed.
func (r *Engine) forgetStop(runID int64, failedWith string, endErr error, endFailed func(reason string) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.stops[runID]; ok {
		s.failedWith, s.endErr = failedWith, endErr
		close(s.ended)
		delete(r.stops, runID)
	}
	if endErr == nil {
		return
	}
	if r.stops == nil {
		r.stops = map[int64]*runStop{}
	}
	r.stops[runID] = &runStop{
		stop:        func(cause error) { go r.endStopped(runID, cause, endFailed) },
		ended:       make(chan struct{}),
		agentExited: true,
	}
}

// endStopped stores run runID, whose agent has already ended, failed with the reason of the stop cause.
func (r *Engine) endStopped(runID int64, cause error, endFailed func(reason string) error) {
	var reason string
	if s, ok := errors.AsType[*stopError](cause); ok {
		reason = s.reason
	}
	err := endFailed(reason)
	var failedWith string
	if err == nil {
		failedWith = reason
	}
	r.forgetStop(runID, failedWith, err, endFailed)
}

// stopHistory is the history StopRun gave for run runID when the run ends with status and reason because of that stop,
// else nil.
func (r *Engine) stopHistory(runID int64, status factory.Status, reason string) *factory.HistoryEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stops[runID]
	if !ok || !s.stopping || status != factory.RunFailed || reason != s.reason {
		return nil
	}
	return s.history
}

// stopReason is the reason StopRun gave, when it stopped the run whose context is runCtx.
func stopReason(runCtx context.Context) (string, bool) {
	var s *stopError
	if errors.As(context.Cause(runCtx), &s) {
		return s.reason, true
	}
	return "", false
}

// orStopped is the stop's reason when the run whose context is runCtx was stopped, else reason.
func orStopped(runCtx context.Context, reason string) string {
	if why, ok := stopReason(runCtx); ok {
		return why
	}
	return reason
}

// limitOrStopped is the time limit's reason when the run whose context is runCtx reached its limit, else orStopped's.
func limitOrStopped(runCtx context.Context, limit time.Duration, reason string) string {
	if errors.Is(context.Cause(runCtx), errTimeLimit) {
		return "stopped at the time limit of " + formatLimit(limit)
	}
	return orStopped(runCtx, reason)
}
