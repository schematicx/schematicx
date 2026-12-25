package run

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

// The kinds of a pull request's reviewer.
const (
	ReviewerPerson = "person"
	ReviewerApp    = "app"
)

// The states of a pull request's reviewer: an open request, or what the reviewer's reviews add up to.
const (
	ReviewRequested        = "requested"
	ReviewCommented        = "commented"
	ReviewChangesRequested = "changes_requested"
	ReviewApproved         = "approved"
	ReviewDismissed        = "dismissed"
)

// PullRequestReview is one reviewer of a pull request and where GitHub says their review stands. Name is the login,
// an app's without "[bot]". At is when the deciding review was submitted, zero for a request, as GitHub does not say
// when one was made.
type PullRequestReview struct {
	Login  string
	Name   string
	Kind   string
	State  string
	Avatar string
	At     time.Time
}

// PullRequestReviews gives one entry for each reviewer of pr, from its requested reviewers and its reviews (oldest
// first): requested while a request is open, even after an earlier review; else the latest of their approval,
// requested changes or dismissal, which a later comment does not replace; else commented. Pending reviews and the
// author's own are left out. The requested reviewers come first, then the others in the order they first reviewed.
func PullRequestReviews(pr github.PullRequest, reviews []github.Review) []PullRequestReview {
	var out []PullRequestReview
	index := map[string]int{}
	add := func(user github.User) int {
		key := strings.ToLower(user.Login)
		if i, ok := index[key]; ok {
			return i
		}
		kind, name := ReviewerPerson, user.Login
		if user.IsBot {
			kind, name = ReviewerApp, strings.TrimSuffix(user.Login, "[bot]")
		}
		index[key] = len(out)
		out = append(out, PullRequestReview{Login: user.Login, Name: name, Kind: kind, Avatar: user.AvatarURL})
		return len(out) - 1
	}
	isAuthor := func(login string) bool { return pr.Author.Login != "" && strings.EqualFold(login, pr.Author.Login) }
	requested := map[int]bool{}
	for _, user := range pr.RequestedReviewers {
		if user.Login != "" && !isAuthor(user.Login) {
			i := add(user)
			out[i].State = ReviewRequested
			requested[i] = true
		}
	}
	for _, rv := range reviews {
		state := reviewState(rv.State)
		if rv.Author == "" || isAuthor(rv.Author) || state == "" {
			continue
		}
		i := add(github.User{Login: rv.Author, AvatarURL: rv.AuthorAvatarURL, IsBot: rv.AuthorIsBot})
		if rv.AuthorAvatarURL != "" {
			out[i].Avatar = rv.AuthorAvatarURL
		}
		if requested[i] || state == ReviewCommented && out[i].State != "" && out[i].State != ReviewCommented {
			continue
		}
		out[i].State, out[i].At = state, submittedAt(rv.SubmittedAt)
	}
	return out
}

// reviewState is the reviewer state a submitted review of GitHub's state gives, "" for a pending or unknown one.
func reviewState(state string) string {
	switch state {
	case "APPROVED":
		return ReviewApproved
	case "CHANGES_REQUESTED":
		return ReviewChangesRequested
	case "DISMISSED":
		return ReviewDismissed
	case "COMMENTED":
		return ReviewCommented
	}
	return ""
}

// submittedAt is GitHub's submitted_at, zero when it is missing or not RFC 3339.
func submittedAt(at string) time.Time {
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

// recordReviews reads the reviews of pr in repo from GitHub within readCtx and stores its reviewers for run runID
// within storeCtx, reporting whether it stored them. A failed read or write is logged and keeps the stored reviewers.
func (r *Runner) recordReviews(readCtx, storeCtx context.Context, runID int64, repo string, pr github.PullRequest,
	log *slog.Logger,
) bool {
	reviews, err := r.Pulls.Reviews(readCtx, repo, pr.Number)
	if err != nil {
		log.Error("read the reviews of a work item's PR; the stored reviewers stay", "err", err)
		return false
	}
	if err := r.Store.SetPullRequestReviews(storeCtx, runID, PullRequestReviews(pr, reviews)); err != nil {
		log.Error("record the reviewers of a work item's PR", "err", err)
		return false
	}
	return true
}
