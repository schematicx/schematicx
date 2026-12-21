package run

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotRunning is StopRun's answer for a run whose agent is not running in this runner, or is already being stopped.
var ErrNotRunning = errors.New("the run is not running")

// ErrEndedFirst is StopRun's answer for a run that ended some other way, such as its agent's finish, before the stop
// took hold.
var ErrEndedFirst = errors.New("the run ended before it could be stopped")

// stopRequest is the cause a stopped run's context is cancelled with.
type stopRequest struct{ reason string }

func (s *stopRequest) Error() string { return "stopped: " + s.reason }

// runStop stops one running run: stop cancels its agent's context, and ended is closed once the run has ended, with
// failedWith set to the reason it was stored failed with, "" when it was not.
type runStop struct {
	stop       context.CancelCauseFunc
	ended      chan struct{}
	failedWith string
	stopping   bool
}

// StopRun stops the agent of run runID, killing its processes; the run ends as failed with reason, its worktree is
// removed as a failed run's is, and it can then be retried. It waits until the run has ended or ctx is done. A run
// that is not running answers ErrNotRunning, and one that ended otherwise before the stop took hold ErrEndedFirst.
func (r *Runner) StopRun(ctx context.Context, runID int64, reason string) error {
	r.mu.Lock()
	s, ok := r.stops[runID]
	if ok && s.stopping {
		ok = false
	}
	if ok {
		s.stopping = true
	}
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("stop run %d: %w", runID, ErrNotRunning)
	}
	s.stop(&stopRequest{reason: reason})
	select {
	case <-s.ended:
		if s.failedWith != reason {
			return fmt.Errorf("stop run %d: %w", runID, ErrEndedFirst)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop run %d: %w", runID, context.Cause(ctx))
	}
}

// stoppable makes run runID stoppable through stop until forgetStop.
func (r *Runner) stoppable(runID int64, stop context.CancelCauseFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stops == nil {
		r.stops = map[int64]*runStop{}
	}
	r.stops[runID] = &runStop{stop: stop, ended: make(chan struct{})}
}

// forgetStop tells a StopRun waiting on run runID that it has ended, stored failed with failedWith unless that is "".
func (r *Runner) forgetStop(runID int64, failedWith string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.stops[runID]; ok {
		s.failedWith = failedWith
		close(s.ended)
		delete(r.stops, runID)
	}
}

// stopReason is the reason StopRun gave, when it stopped the run whose context is runCtx.
func stopReason(runCtx context.Context) (string, bool) {
	var s *stopRequest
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
