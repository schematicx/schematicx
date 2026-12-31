package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
)

// DefaultRunnerReturnWait is how long Recover waits for the runner of a run it goes on with to extend or report on the
// run's job.
const DefaultRunnerReturnWait = 10 * time.Minute

// RunnerLostReason is the failure reason of a run Recover went on with whose runner did not extend or report on the
// run's job within RunnerReturnWait.
const RunnerLostReason = "its runner did not come back within 10 minutes of the engine's restart"

func (r *Engine) runnerReturnWait() time.Duration {
	if r.RunnerReturnWait <= 0 {
		return DefaultRunnerReturnWait
	}
	return r.RunnerReturnWait
}

// reattachedRun is a run Recover goes on with: its work item, station, turns and the job its runner holds.
type reattachedRun struct {
	w          factory.WorkItem
	station    factory.Station
	spawnRunID int64
	agent      *AgentRef
	box        *finishBox
	turns      *agentTurns
	job        *jobWait
	stopRun    context.CancelCauseFunc
	cancel     context.CancelFunc
	log        *slog.Logger
}

// reattach goes on under ctx with rr, a run left running or parked by an earlier process whose turn job holds, as the
// run would have without the restart, with its finish box as that process stored it, and reports whether it does. It does not for a run whose MCP token, request, station or
// MCP servers cannot be had again, which Recover then fails. Its error is only a failing store.
func (r *Engine) reattach(ctx context.Context, rr factory.RunningRun, job factory.ResumableJob) (bool, error) {
	ref := factory.Ref(rr.Letter, rr.Number)
	log := r.Logger.With("work_item", ref, "run", rr.ID)
	resume, err := r.Store.RunResume(ctx, rr.ID)
	if err != nil {
		return false, err
	}
	if resume.MCPTokenHash == "" {
		log.Warn("the run has no MCP token to go on with after the restart")
		return false, nil
	}
	sr, found, err := r.Store.LiveRunByMCPTokenHash(ctx, resume.MCPTokenHash)
	if err != nil {
		return false, err
	}
	if !found || sr.ID != rr.ID {
		log.Warn("the run's MCP token names no running run of it")
		return false, nil
	}
	var req runner.TurnRequest
	if err := json.Unmarshal(job.Request, &req); err != nil {
		log.Warn("could not read the request of the run's turn", "err", err)
		return false, nil
	}
	w, err := r.Store.WorkItem(ctx, rr.Letter, rr.Number)
	if err != nil {
		return false, err
	}
	stationName := w.Station
	ra := &reattachedRun{w: w, log: log}
	if sr.Spawner != nil {
		stationName = sr.RunStation
		ra.spawnRunID = rr.ID
		ra.agent = &AgentRef{Station: sr.RunStation, Number: sr.AgentNumber}
	}
	configured := r.configuredServers()
	_, station, ok := r.findStation(w.Factory, stationName)
	if !ok {
		log.Warn("the run's station is not in the definition", "station", stationName)
		return false, nil
	}
	if sr.Spawner != nil {
		station = spawnedStation(station)
	}
	ra.station = station
	deadline := resume.Deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(req.TimeLimit)
	}
	stopCtx, stopRun := context.WithCancelCause(ctx)
	runCtx, cancel := context.WithDeadlineCause(stopCtx, deadline, errTimeLimit)
	ra.stopRun, ra.cancel = stopRun, cancel
	if reason, signIn := r.connectServers(runCtx, rr.ID, station, configured); reason != "" || signIn != "" {
		cancel()
		stopRun(nil)
		log.Warn("could not connect the run to its MCP servers again", "reason", reason)
		return false, nil
	}
	r.bindServers(rr.ID, resume.MCPTokenHash)
	grant, err := r.runGrant(ctx, rr.ID, w, resume.Branch, station, time.Until(deadline))
	if err != nil {
		r.releaseServers(rr.ID)
		cancel()
		stopRun(nil)
		return false, err
	}
	r.holdGrant(grant, "")
	if err := r.renewGrant(ctx, rr.ID); err != nil {
		log.Error("renew the run's grant at the gateway; it is renewed again on the next pass", "err", err)
	}
	r.stoppable(rr.ID, stopRun, deadline)
	ra.box = r.reopenFinishBox(ctx, rr.ID, w, resume.Box, resume.Parked)
	release := r.holdReattachedPlace(rr.ID, ref, job.Holder)
	t := turn{runID: rr.ID, ref: ref, session: &sessionStore{stored: resume.Session != ""}, agent: ra.agent}
	ra.turns = &agentTurns{
		t: t, req: req, prompt: req.Prompt, session: req.Session, fallback: resume.Fallback, reminded: resume.Reminded,
		total: resume.Usage, station: station, spawnRunID: ra.spawnRunID, box: ra.box, log: log,
	}
	taken := make(chan struct{})
	close(taken)
	ra.job = &jobWait{
		id: job.ID, t: t, taken: true, takenCh: taken, holder: job.Holder, ended: make(chan jobEnd, 1),
		stoppedCh: make(chan struct{}), lapsedCh: make(chan struct{}),
		leaseUntil: r.now().Add(r.runnerReturnWait()), unreturned: true,
	}
	r.jobs.restore(ra.job)
	log.Info("going on with the run after the restart; waiting for its runner", "holder", job.Holder)
	r.reattached.Add(1)
	go func() {
		defer r.reattached.Done()
		defer r.Wake()
		defer release()
		r.goOn(ctx, runCtx, rr.ID, ra)
	}()
	return true, nil
}

// goOn waits for the turns of ra, run runID, within runCtx, and ends the run as runStarted does.
func (r *Engine) goOn(ctx, runCtx context.Context, runID int64, ra *reattachedRun) {
	end := func(ctx context.Context, reason string, finish *factory.Finish) error {
		if ra.agent != nil {
			return r.endSpawned(ctx, runID, ra.w.Ref(), ra.agent, reason, finish)
		}
		return r.end(ctx, runID, ra.w, reason, finish)
	}
	detached := false
	// The box stays open until the run has ended, so a finish call in between answers that the run has ended.
	defer func() { r.closeRun(runID, detached) }()
	var failedWith string
	var endErr error
	endFailed := func(reason string) error { return end(context.WithoutCancel(ctx), reason, nil) }
	defer func() {
		if !detached {
			r.forgetStop(runID, failedWith, endErr, endFailed)
		}
	}()
	reason, finish, err := r.reattachedTurns(ctx, runCtx, runID, ra)
	detached = errors.Is(err, errDetached)
	// A parked run whose runner is lost has no worktree left to resume in, so it fails to be retried instead of waiting.
	if reason == RunnerLostReason && err == nil && ra.box.forgetAsk() {
		err = r.Store.UnparkRun(context.WithoutCancel(ctx), runID)
	}
	var runErr error
	failedWith, endErr, runErr = r.settleRun(ctx, runID, ra.w, ra.agent, ra.box, reason, finish, err, end)
	if runErr != nil && ctx.Err() == nil {
		ra.log.Error("go on with the run after the restart", "err", runErr)
	}
}

// reattachedTurns waits for ra's job and runs its later turns within runCtx, then releases what the run held as runAgent does, and
// returns as runAgent does. A run whose runner did not come back gets its worktree removed instead, as Recover's
// failed runs do, by whichever runner is announced.
func (r *Engine) reattachedTurns(ctx, runCtx context.Context, runID int64, ra *reattachedRun) (string, *factory.Finish,
	error,
) {
	storeCtx := context.WithoutCancel(ctx)
	defer ra.stopRun(nil)
	defer ra.cancel()
	// A turn left to its runner at the engine's shutdown keeps its grant, folders, servers and tools, for the restarted
	// engine and for the calls its agent makes until the server stops.
	detached := false
	defer func() {
		if !detached {
			r.releaseServers(runID)
			r.endGrant(storeCtx, runID, ra.log)
			r.agentEnded(runID)
		}
	}()
	procCtx, stop := context.WithCancelCause(runCtx)
	defer stop(nil)
	go r.stopAfterFinish(procCtx, ra.box, stop)
	reason, finish, err := r.runTurns(ctx, runCtx, procCtx, ra.turns, ra.job)
	stop(nil)
	if detached = errors.Is(err, errDetached); detached {
		return reason, finish, err
	}
	if reason != RunnerLostReason {
		r.releaseFolders(ctx, runID, ra.w, ra.station, ra.spawnRunID, ra.box, ra.w.Repo != "", ra.log)
		return reason, finish, err
	}
	r.agentEnded(runID)
	ref := ra.w.Ref()
	r.forgetRefHolder(ref, ra.job.holder)
	for _, c := range lostRunCleanups(ref, ra.w.Repo, runID, ra.spawnRunID) {
		if cleanupErr := r.cleanUpNow(ctx, storeCtx, c); cleanupErr != nil {
			ra.log.Error("store the removal of the run's folders", "kind", c.Kind, "err", cleanupErr)
		}
	}
	return reason, finish, err
}

// closeRun closes the finish box of run runID, whose goroutine returns, unless its turn was left to its runner: then
// its box, servers and stop stay until ReleaseDetached, so a call its agent makes before the server stops is still
// carried out and stored for the restarted engine.
func (r *Engine) closeRun(runID int64, detached bool) {
	if !detached {
		r.closeFinishBox(runID)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.detachedRuns = append(r.detachedRuns, runID)
}

// ReleaseDetached ends what the runs whose turns were left to their runners at the shutdown still hold in this
// engine: their servers, finish boxes and stops. Call it once the server that serves their tools has stopped.
func (r *Engine) ReleaseDetached() {
	r.mu.Lock()
	runIDs := r.detachedRuns
	r.detachedRuns = nil
	r.mu.Unlock()
	for _, runID := range runIDs {
		r.releaseServers(runID)
		r.closeFinishBox(runID)
		r.forgetStop(runID, "", nil, nil)
	}
}
