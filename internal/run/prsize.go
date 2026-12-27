package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/process"

	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/worktree"
)

// gitMeasureLimit bounds each git call of measuring: a stuck remote must not hold the clone's lock, which runs also
// wait on, for long.
const gitMeasureLimit = 60 * time.Second

// squashSubject is the subject GitHub writes for a squash merge: the PR's title, then its number.
var squashSubject = regexp.MustCompile(`^(.*) \(#(\d+)\)$`)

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
func (r *Runner) WaitMeasures() {
	r.measures.Wait()
}

// measureOnEnd stores the size of w's PR, stored with run runID, when w moves to End, in any factory. It measures in
// the background so the move never waits on a fetch; a failure is logged and swallowed, as the size is only a
// statistic. Recreates MergedPullRequestSizing.workItemEnded of the old engine at 723c29a5.
func (r *Runner) measureOnEnd(ctx context.Context, w factory.WorkItem, runID int64, next string) {
	if next != factory.End {
		return
	}
	ctx = context.WithoutCancel(ctx)
	log := r.Logger.With("work_item", w.Ref(), "repo", w.Repo)
	r.measures.Go(func() {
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
func (r *Runner) MeasurePullRequest(ctx context.Context, repo string, number int) error {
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
func (r *Runner) MeasureUnmeasured(ctx context.Context) {
	repos := make([]string, 0, len(r.Repos))
	for _, repo := range r.Repos {
		repos = append(repos, repo.GitHub)
	}
	unmeasured, err := r.Store.UnmeasuredPullRequests(ctx, repos)
	if err != nil {
		if ctx.Err() == nil {
			r.Logger.Error("list unmeasured pull requests", "err", err)
		}
		return
	}
	byClone := map[string][]int{}
	for repo, numbers := range unmeasured {
		if clone, ok := r.repo(repo); ok {
			byClone[clone.GitHub] = append(byClone[clone.GitHub], numbers...)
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
// reading that branch once under the clone's lock. A failure for one PR goes to failed and the others go on; the
// error is one that stopped them all.
func (r *Runner) measureRepo(ctx context.Context, repo string, numbers []int, failed func(number int, err error)) error {
	clone, ok := r.repo(repo)
	if !ok {
		return fmt.Errorf("no clone of %s is in the config", repo)
	}
	unlock, err := worktree.LockClone(ctx, clone.Path)
	if err != nil {
		return err
	}
	defer unlock()
	squashes, err := r.squashCommits(ctx, repo, clone.Path)
	if err != nil {
		return err
	}
	for _, number := range numbers {
		squash, ok := squashes[number]
		if !ok {
			continue
		}
		diff, err := gitLimited(ctx, clone.Path, "-c", "core.quotePath=false", "diff", "-w", "-U0", "-M", "--no-color",
			"--no-ext-diff", "--no-textconv", squash.MergeCommit+"^", squash.MergeCommit)
		if err != nil {
			failed(number, fmt.Errorf("diff %s: %w", squash.MergeCommit, err))
			continue
		}
		squash.Repo, squash.Number, squash.ChangedLines = repo, number, usage.ChangedLines(diff)
		if err := r.Store.RecordPullRequestSize(ctx, squash); err != nil {
			failed(number, err)
		}
	}
	return nil
}

// squashCommits returns the squash commits on clone's default branch, brought up to date first (a failed fetch
// measures with what the clone has), by PR number; the newest commit wins for a number two subjects name. Each holds
// the commit, the PR's title and the committer date. Recreates PullRequestSizes.squashCommits at 723c29a5.
func (r *Runner) squashCommits(ctx context.Context, repo, clone string) (map[int]usage.PullRequestSize, error) {
	branch, err := r.measureBranch(ctx, repo, clone)
	if err != nil {
		return nil, err
	}
	refspec := "+refs/heads/" + branch + ":refs/remotes/origin/" + branch
	if _, err := gitLimited(ctx, clone, "fetch", "--quiet", "origin", refspec); err != nil {
		r.Logger.Warn("fetch the default branch to measure pull requests; measuring with what the clone has",
			"repo", repo, "branch", branch, "err", err)
	}
	history, err := gitLimited(ctx, clone, "log", "--first-parent", "--format=%H%x1f%cI%x1f%s",
		"refs/remotes/origin/"+branch)
	if err != nil {
		return nil, err
	}
	squashes := map[int]usage.PullRequestSize{}
	for line := range strings.SplitSeq(history, "\n") {
		fields := strings.Split(line, "\x1f")
		if len(fields) != 3 {
			continue
		}
		match := squashSubject.FindStringSubmatch(fields[2])
		if match == nil {
			continue
		}
		number, err := strconv.Atoi(match[2])
		if err != nil {
			continue
		}
		if _, newer := squashes[number]; newer {
			continue
		}
		mergedAt, err := time.Parse(time.RFC3339, fields[1])
		if err != nil {
			return nil, fmt.Errorf("committer date of %s: %w", fields[0], err)
		}
		squashes[number] = usage.PullRequestSize{MergeCommit: fields[0], Title: match[1], MergedAt: mergedAt.UTC()}
	}
	return squashes, nil
}

// measureBranch is the default branch origin/HEAD points at in clone, else the one GitHub names for repo.
func (r *Runner) measureBranch(ctx context.Context, repo, clone string) (string, error) {
	if out, err := gitLimited(ctx, clone, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(strings.TrimSpace(out), "origin/"), nil
	}
	if r.Pulls == nil {
		return "", errors.New("origin/HEAD is not set and no GitHub client names the default branch")
	}
	return r.Pulls.DefaultBranch(ctx, repo)
}

// gitLimited runs git in dir within gitMeasureLimit and returns its standard output alone, so a warning on standard
// error never reads as part of a diff or log.
func gitLimited(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitMeasureLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with arguments the program builds, no shell
	process.KillGroupOnCancel(cmd)
	cmd.WaitDelay = process.DrainDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
