// This file exists only so that the package run_test tests not yet moved here can reach these hooks; part 2 removes it.

package engine

import (
	"context"
	"os"
	"path/filepath"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/runner"
)

// AfterStopLands calls landed once a StopRun of run runID has cancelled the run's context; false when the run is not
// stoppable.
func (r *Runner) AfterStopLands(runID int64, landed func()) bool {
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

// ReviewersOf gives the reviewers of pr with reviews as the runner names and orders them when it records them.
func (r *Runner) ReviewersOf(ctx context.Context, pr github.PullRequest, reviews []github.Review) []factory.PullRequestReview {
	return PullRequestReviews(pr, reviews, r.configuredReviewers(ctx))
}

// FailTmpRemovalOf makes r's removal of the folder name under <home>/tmp fail with err, as a filesystem refusing it
// would; other folders are removed as usual.
func (r *Runner) FailTmpRemovalOf(name string, err error) {
	r.failTmpRemoval(func(dir string) bool { return filepath.Base(dir) == name }, err)
}

// FailEveryTmpRemoval makes r's removal of any folder that exists under <home>/tmp fail with err, as a filesystem
// refusing it would; making a new folder there still works.
func (r *Runner) FailEveryTmpRemoval(err error) {
	r.failTmpRemoval(func(string) bool { return true }, err)
}

func (r *Runner) failTmpRemoval(refused func(dir string) bool, err error) {
	r.removeTmpTree = func(home, dir string) error {
		if _, statErr := os.Lstat(dir); statErr == nil && refused(dir) {
			return err
		}
		return runner.RemoveTmpDir(home, dir)
	}
}

// BeforeTmpRemovalOf makes r call before right before it removes the folder name under <home>/tmp.
func (r *Runner) BeforeTmpRemovalOf(name string, before func()) {
	r.removeTmpTree = func(home, dir string) error {
		if filepath.Base(dir) == name {
			before()
		}
		return runner.RemoveTmpDir(home, dir)
	}
}
