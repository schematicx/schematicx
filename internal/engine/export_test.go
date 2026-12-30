package engine

import (
	"context"
	"log/slog"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// AfterStopLands calls landed once a StopRun of run runID has cancelled the run's context; false when the run is not
// stoppable.
func (r *Engine) AfterStopLands(runID int64, landed func()) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.stops[runID]
	if !ok {
		return false
	}
	stop := s.stop
	s.stop = context.CancelCauseFunc(func(cause error) {
		stop(cause)
		landed()
	})
	return true
}

// ReviewersOf gives the reviewers of pr with reviews as the engine names and orders them when it records them.
func (r *Engine) ReviewersOf(ctx context.Context, pr github.PullRequest, reviews []github.Review) []factory.PullRequestReview {
	return PullRequestReviews(pr, reviews, r.configuredReviewers(ctx))
}

// AfterRunsOn has TakeJob call f each time it has read which runs hold the holder's places, before it looks for their
// jobs.
func (r *Engine) AfterRunsOn(f func()) {
	r.afterRunsOn = f
}

// HoldGrant keeps grant as given to the gateway at the start of its run's turn.
func (r *Engine) HoldGrant(grant factory.RunGrant) { r.holdGrant(grant) }

// Regrant sends run runID's held grant to the gateway again.
func (r *Engine) Regrant(ctx context.Context, runID int64) error { return r.regrant(runID)(ctx) }

// RenewHeld renews the grant of each run going on, as each pass does.
func (r *Engine) RenewHeld(ctx context.Context) { r.renewHeld(ctx) }

// EndGrant ends run runID's grant as the end of its run's turn does.
func (r *Engine) EndGrant(ctx context.Context, runID int64) {
	r.endGrant(ctx, runID, slog.New(slog.DiscardHandler))
}

// GrantLockWaiters is how many wait for run runID's grant lock while another holds it.
func (r *Engine) GrantLockWaiters(runID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.grantLocks[runID]; l != nil {
		return l.users - 1
	}
	return 0
}
