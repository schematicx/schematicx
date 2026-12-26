package run

import (
	"context"
	"path/filepath"

	"github.com/schematicx/schematicx/internal/github"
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
func (r *Runner) ReviewersOf(ctx context.Context, pr github.PullRequest, reviews []github.Review) []PullRequestReview {
	return PullRequestReviews(pr, reviews, r.configuredReviewers(ctx))
}

// RemoveRunTmpDir removes dir, a run's folder directly under <home>/tmp, as a run's end does.
func RemoveRunTmpDir(home, dir string) error {
	return removeRunTmpDir(home, dir)
}

// FailTmpRemovalOf makes r's removal of the folder name under <home>/tmp fail with err, as a filesystem refusing it
// would; other folders are removed as usual.
func (r *Runner) FailTmpRemovalOf(name string, err error) {
	r.removeTree = func(home, dir string) error {
		if filepath.Base(dir) == name {
			return err
		}
		return removeRunTmpDir(home, dir)
	}
}
