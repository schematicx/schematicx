package factory

import (
	"fmt"
	"time"
)

// The kinds of a pull request's reviewer.
const (
	ReviewerAgent  = "agent"
	ReviewerApp    = "app"
	ReviewerPerson = "person"
)

// The states of a pull request's reviewer: an open request, or what the reviewer's reviews add up to.
const (
	ReviewRequested        = "requested"
	ReviewCommented        = "commented"
	ReviewChangesRequested = "changes_requested"
	ReviewApproved         = "approved"
	ReviewDismissed        = "dismissed"
)

// PullRequestReview is one reviewer of a pull request and where GitHub says their review stands. Name is an agent's or
// a configured app's name in the configuration, another app's login without "[bot]", a person's login. At is when the
// deciding review was submitted, zero for a request, as GitHub does not say when one was made.
type PullRequestReview struct {
	Login  string
	Name   string
	Kind   string
	State  string
	Avatar string
	At     time.Time
}

// PostedReview is a review a run posted on its work item's PR, as the engine keeps it: GitHub may dismiss its own copy
// once the PR moves on.
type PostedReview struct {
	// Identity is the posts_as name it was posted as, "" for the main token.
	Identity string
	Login    string
	// Verdict is review_pr's: approve, request_changes or comment.
	Verdict  string
	Commit   string
	ReviewID int64
	URL      string
	At       time.Time
}

// NewerReviewError is a store's refusal to move a review's head when a review other than that one is the latest
// finished.
type NewerReviewError struct {
	Latest Run
}

func (e *NewerReviewError) Error() string {
	return fmt.Sprintf("%s %d is the latest finished review", e.Latest.Station, e.Latest.Number)
}

// LatestReview is the done run among runs, spawned or on the main line, that isReview accepts and that ended last, and
// false when there is none. An older review that saw a later head does not count.
// Recreates RunQueries.reviewedHead of the old engine at 723c29a5.
func LatestReview(runs []Run, isReview func(r Run) bool) (Run, bool) {
	var latest *Run
	for i, r := range runs {
		if r.Status != RunDone || (latest != nil && r.EndedAt.Before(latest.EndedAt)) {
			continue
		}
		if isReview(r) {
			latest = &runs[i]
		}
	}
	if latest == nil {
		return Run{}, false
	}
	return *latest, true
}
