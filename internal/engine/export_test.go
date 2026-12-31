package engine

import (
	"context"
	"log/slog"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
)

// ErrRunEnded is act's error for a run that has ended.
var ErrRunEnded = errRunEnded

// Act is act: it has the runner holding the work item ref's folder carry out req for run runID.
func (r *Engine) Act(ctx context.Context, ref string, runID int64, req runner.ActionRequest) (runner.ActionAnswer,
	error,
) {
	return r.act(ctx, ref, runID, req)
}

// AfterActionAsked has act call f with the work item's ref each time an action is asked, before it waits for the
// ref's earlier actions.
func (r *Engine) AfterActionAsked(f func(ref string)) {
	r.afterActionAsked = f
}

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

// AfterHeldCleanupsRead has HeldPlaces call f between reading the clean-ups going and the places runs hold.
func (r *Engine) AfterHeldCleanupsRead(f func()) {
	r.afterHeldCleanupsRead = f
}

// WaitForCleanups waits until every clean-up the engine sent has been tried.
func (r *Engine) WaitForCleanups() {
	r.cleanups.wait()
}

// Working is how many runs hold a place, on a runner or none.
func (r *Engine) Working() int {
	return r.workingCount()
}

// SendDueCleanups is sendDueCleanups: it sends each due clean-up not going yet.
func (r *Engine) SendDueCleanups(ctx context.Context) error {
	return r.sendDueCleanups(ctx)
}

// RunsAgent makes the agent of run runID count as running in this engine, as during its turn, until AgentEnded.
func (r *Engine) RunsAgent(runID int64) {
	r.stoppable(runID, func(error) {}, time.Time{})
}

// BeforeCallsWait has agentEnded call f once the agent counts as ended, before it waits for the calls admitted before.
func (r *Engine) BeforeCallsWait(f func()) {
	r.beforeCallsWait = f
}

// BeforeDetach has the engine's shutdown call f just before it detaches a job left to its runner.
func (r *Engine) BeforeDetach(f func()) {
	r.beforeDetach = f
}

// AgentEnded is agentEnded: the agent of run runID has ended.
func (r *Engine) AgentEnded(runID int64) {
	r.agentEnded(runID)
}

// HoldGrant keeps grant as given to the gateway at the start of its run's turn.
func (r *Engine) HoldGrant(grant factory.RunGrant) { r.holdGrant(grant, "") }

// RunAuthorization is the key for git that run runID's live grant answered.
func (r *Engine) RunAuthorization(runID int64) string { return r.runAuthorization(runID) }

// Regrant sends run runID's held grant to the gateway again.
func (r *Engine) Regrant(ctx context.Context, runID int64) error { return r.regrant(runID)(ctx) }

// GiveGrant gives grant to the gateway as the start of a run's turn does.
func (r *Engine) GiveGrant(ctx context.Context, grant factory.RunGrant) error {
	return r.giveGrant(ctx, grant)
}

// EndUnended ends again the grants whose end failed, as each pass does first.
func (r *Engine) EndUnended(ctx context.Context) { r.endUnended(ctx) }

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
