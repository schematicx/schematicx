package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/usage"
)

// background tracks goroutines that outlive the call that started them, so Wait can join them; unlike a WaitGroup,
// Go may be called while another goroutine waits.
type background struct {
	mu      sync.Mutex
	pending int
	idle    *sync.Cond
}

// Go runs f in a new goroutine that Wait waits for.
func (b *background) Go(f func()) {
	b.mu.Lock()
	b.pending++
	b.mu.Unlock()
	go func() {
		defer func() {
			b.mu.Lock()
			b.pending--
			if b.idle != nil {
				b.idle.Broadcast()
			}
			b.mu.Unlock()
		}()
		f()
	}()
}

// Wait returns once no goroutine started by Go is running.
func (b *background) Wait() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idle == nil {
		b.idle = sync.NewCond(&b.mu)
	}
	for b.pending > 0 {
		b.idle.Wait()
	}
}

// WaitMeasures returns once the measuring of every PR whose work item moved to End has ended.
func (r *Engine) WaitMeasures() {
	r.measures.Wait()
}

// StopMeasures ends the measuring of the PRs whose work items moved to End and waits for it, for when the runners that
// answer its actions stop. Measures started after it end at once.
func (r *Engine) StopMeasures() {
	stopped := r.measuresStoppedChan()
	r.stopMeasures.Do(func() { close(stopped) })
	r.measures.Wait()
}

func (r *Engine) measuresStoppedChan() chan struct{} {
	r.measuringOnce.Do(func() { r.measuresStopped = make(chan struct{}) })
	return r.measuresStopped
}

// measureOnEnd stores the size of w's PR, stored with run runID, when w moves to End, in any factory. It measures in
// the background so the move never waits on a fetch; a failure is logged and swallowed, as the size is only a
// statistic. Recreates MergedPullRequestSizing.workItemEnded of the old engine at 723c29a5.
func (r *Engine) measureOnEnd(ctx context.Context, w factory.WorkItem, runID int64, next string) {
	if next != factory.End {
		return
	}
	// Not ended with ctx, which may be a request's, but by StopMeasures.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stopped := r.measuresStoppedChan()
	log := r.Logger.With("work_item", w.Ref(), "repo", w.Repo)
	r.measures.Go(func() {
		measured := make(chan struct{})
		defer close(measured)
		defer cancel()
		go func() {
			select {
			case <-stopped:
				cancel()
			case <-measured:
			}
		}()
		number, _, err := r.Store.PullRequest(ctx, runID)
		if err != nil {
			log.Error("read the pull request of a work item at end", "err", err)
			return
		}
		if number == 0 {
			return
		}
		if err := r.MeasurePullRequest(ctx, w.Repo, number); err != nil {
			log.Warn("measure the pull request of a work item at end", "pr", number, "err", err)
		}
	})
}

// MeasurePullRequest stores the size of repo's PR number, measured by usage.ChangedLines on its squash commit on the
// default branch of the factory's clone. A PR with no squash commit there (not merged yet, or merged another way)
// gets no row; a stored row is never changed. Recreates PullRequestSizes.record and recordRepo of the old engine at
// 723c29a5.
func (r *Engine) MeasurePullRequest(ctx context.Context, repo string, number int) error {
	var failure error
	if err := r.measureRepo(ctx, repo, []int{number}, func(_ int, err error) { failure = err }); err != nil {
		return err
	}
	return failure
}

// MeasureUnmeasured measures, as MeasurePullRequest does, every work item's PR of a configured repo that has no stored
// size, with one fetch and one log per repo. It retries the PRs whose measuring at end failed or came before their
// squash commit reached the default branch. Failures are logged and swallowed per repo and per PR. Recreates
// PullRequestSizes.backfill of the old engine at 723c29a5, sizes only.
func (r *Engine) MeasureUnmeasured(ctx context.Context) {
	unmeasured, err := r.Store.UnmeasuredPullRequests(ctx, r.Repos)
	if err != nil {
		if ctx.Err() == nil {
			r.Logger.Error("list unmeasured pull requests", "err", err)
		}
		return
	}
	byClone := map[string][]int{}
	for repo, numbers := range unmeasured {
		if name, ok := r.repo(repo); ok {
			byClone[name] = append(byClone[name], numbers...)
		}
	}
	for repo, numbers := range byClone {
		log := r.Logger.With("repo", repo)
		failed := func(number int, err error) {
			if ctx.Err() == nil {
				log.Warn("measure an unmeasured pull request", "pr", number, "err", err)
			}
		}
		if err := r.measureRepo(ctx, repo, numbers, failed); err != nil && ctx.Err() == nil {
			log.Warn("measure the unmeasured pull requests of a repo", "prs", numbers, "err", err)
		}
	}
}

// measureRepo stores the size of each of repo's PRs numbers that has a squash commit on the clone's default branch,
// read in one action, asked again with GitHub's default branch when the clone's origin/HEAD is not set. The action
// goes with the latest run of the work item of the first of numbers that has one, which may have ended. A failure for
// one PR goes to prFailed and the others go on; the error is one that stopped them all.
func (r *Engine) measureRepo(ctx context.Context, repo string, numbers []int, prFailed func(number int, err error),
) error {
	if _, ok := r.repo(repo); !ok {
		return fmt.Errorf("no clone of %s is in the config", repo)
	}
	runID, ref, err := r.measuringRun(ctx, repo, numbers)
	if err != nil {
		return err
	}
	measure := func(req runner.MeasureRequest) (runner.Measured, error) {
		answer, err := r.act(ctx, ref, runID, runner.ActionRequest{Kind: runner.ActionMeasureMerged, Measure: req})
		return answer.Measured, failed(answer, err)
	}
	authorization, endRead := r.grantMeasureRead(ctx, repo)
	defer endRead()
	req := runner.MeasureRequest{Repo: repo, Numbers: numbers, Authorization: authorization}
	measured, err := measure(req)
	if err != nil {
		return err
	}
	if measured.OriginHeadUnset {
		if r.Pulls == nil {
			return errors.New("origin/HEAD is not set and no GitHub client names the default branch")
		}
		if req.DefaultBranch, err = r.Pulls.DefaultBranch(ctx, repo); err != nil {
			return err
		}
		if measured, err = measure(req); err != nil {
			return err
		}
		if measured.OriginHeadUnset {
			return errors.New("origin/HEAD is not set and GitHub names no default branch")
		}
	}
	if measured.FetchFailure != "" {
		r.Logger.Warn("fetch the default branch to measure pull requests; measuring with what the clone has",
			"repo", repo, "branch", measured.Branch, "err", measured.FetchFailure)
	}
	for _, pr := range measured.PullRequests {
		if pr.Failure != "" {
			prFailed(pr.Number, errors.New(pr.Failure))
			continue
		}
		size := usage.PullRequestSize{
			Repo: repo, Number: pr.Number, MergeCommit: pr.MergeCommit, Title: pr.Title, MergedAt: pr.MergedAt,
			ChangedLines: pr.ChangedLines,
		}
		if err := r.Store.RecordPullRequestSize(ctx, size); err != nil {
			prFailed(pr.Number, err)
		}
	}
	return nil
}

// readGrantLimit is how long the gateway has to grant or end a read: measuring goes on without a key when the gateway is
// away, and StopMeasures waits for the end at shutdown.
const readGrantLimit = 15 * time.Second

// measureAsks is how often measureRepo's action can be asked: twice when origin/HEAD is not set, each tried twice by act.
const measureAsks = 4

// grantMeasureRead is the Authorization of a key that may fetch repo alone for as long as measuring it may take, and
// the function that ends it. When the gateway grants none, the Authorization is "" and the runner fetches with its own
// key, if it has one.
func (r *Engine) grantMeasureRead(ctx context.Context, repo string) (authorization string, end func()) {
	grantCtx, cancel := context.WithTimeout(ctx, readGrantLimit)
	defer cancel()
	// The gateway ends the grant by its own clock, so until is read from it and not from r.now.
	until := time.Now().Add(readGrantLimit + measureAsks*r.actionLimit(runner.ActionMeasureMerged))
	id, authorization, err := r.remote().GrantRead(grantCtx, repo, until)
	if err != nil {
		r.Logger.Warn("grant a read of a repo to measure pull requests; fetching without it", "repo", repo, "err", err)
		return "", func() {}
	}
	return authorization, func() {
		if id == "" {
			return
		}
		endCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readGrantLimit)
		defer cancel()
		if err := r.remote().EndRead(endCtx, id); err != nil {
			r.Logger.Warn("end the read grant of measuring pull requests", "repo", repo, "err", err)
		}
	}
}

// measuringRun is the latest run, and its work item's ref, of the work item of the first of repo's PRs numbers that
// has a run, or the error of the last PR when none has.
func (r *Engine) measuringRun(ctx context.Context, repo string, numbers []int) (int64, string, error) {
	err := errors.New("no pull request to measure")
	for _, number := range numbers {
		var runID int64
		var ref string
		if runID, ref, err = r.Store.LatestRunOfPullRequest(ctx, repo, number); err == nil {
			return runID, ref, nil
		}
	}
	return 0, "", fmt.Errorf("find a run to measure %s's pull requests with: %w", repo, err)
}
