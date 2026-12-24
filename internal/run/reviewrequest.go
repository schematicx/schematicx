package run

import (
	"context"
	"strings"

	"github.com/schematicx/schematicx/internal/repoyaml"
)

// askReviewersAgain posts the review_request comment of each repo's .factory/repo.yaml on the PR of every wait held for
// approval whose reviewer has given no verdict on the PR's head, once every has passed since its last request, or
// since the hold began before the first. A reviewer such as CodeRabbit refuses a review at its rate limit and never
// asks itself again. Each repo's file is read from its default branch once per call. The request is recorded before it
// is posted, so a crash between the two loses one request rather than posting it twice.
func (r *Runner) askReviewersAgain(ctx context.Context, waits []Wait) {
	if r.Pulls == nil {
		return
	}
	requests := map[string]*repoyaml.ReviewRequest{}
	read := map[string]bool{}
	for _, w := range waits {
		if (w.WaitFor != WaitPersonApproval && w.WaitFor != WaitGitHubApprovals) || w.PR == 0 {
			continue
		}
		repo := strings.ToLower(w.Item.Repo)
		if !read[repo] {
			read[repo] = true
			requests[repo] = r.reviewRequestOf(ctx, w.Item.Repo)
		}
		if request := requests[repo]; request != nil {
			r.askReviewerAgain(ctx, w, *request)
		}
	}
}

// reviewRequestOf is the review_request of repo's .factory/repo.yaml on its default branch, nil when the file is
// missing, names none, or cannot be read or parsed, which is logged.
func (r *Runner) reviewRequestOf(ctx context.Context, repo string) *repoyaml.ReviewRequest {
	log := r.Logger.With("repo", repo)
	base, err := r.Pulls.DefaultBranch(ctx, repo)
	if err != nil {
		log.Error("read the default branch for a review request; no request this pass", "err", err)
		return nil
	}
	content, found, err := r.Pulls.FileAt(ctx, repo, repoyaml.Path, base)
	if err != nil {
		log.Error("read "+repoyaml.Path+" for a review request; no request this pass", "err", err)
		return nil
	}
	if !found {
		return nil
	}
	settings, err := repoyaml.Parse(repo, []byte(content))
	if err != nil {
		log.Error("parse "+repoyaml.Path+" for a review request; no request this pass", "err", err)
		return nil
	}
	return settings.ReviewRequest
}

// askReviewerAgain posts request's comment on w's PR when it is due, as askReviewersAgain says.
func (r *Runner) askReviewerAgain(ctx context.Context, w Wait, request repoyaml.ReviewRequest) {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR, "reviewer", request.Reviewer)
	posted, err := r.Store.ReviewRequests(ctx, w.RunID)
	if err != nil {
		log.Error("read the review requests of a held work item", "err", err)
		return
	}
	last := w.HeldAt
	if len(posted) > 0 {
		last = posted[len(posted)-1]
	}
	now := r.now()
	if now.Sub(last) < request.Every {
		return
	}
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a held work item for a review request", "err", err)
		return
	}
	if pr.State != "open" {
		return
	}
	reviewed, err := r.reviewedHead(ctx, w, request.Reviewer, pr.HeadSHA)
	if err != nil {
		log.Error("read reviews of a held work item's PR for a review request", "err", err)
		return
	}
	if reviewed {
		return
	}
	if err := r.Store.AddReviewRequest(ctx, w.RunID, w.Item.Repo, now); err != nil {
		log.Error("record a review request; nothing is posted", "err", err)
		return
	}
	if err := r.Pulls.CreateComment(ctx, w.Item.Repo, w.PR, request.Comment); err != nil {
		log.Error("post a review request; it counts as tried", "err", err)
		return
	}
	log.Info("asked the reviewer again to review a held work item's PR")
}

// reviewedHead reports whether reviewer approved or requested changes on head of w's PR.
func (r *Runner) reviewedHead(ctx context.Context, w Wait, reviewer, head string) (bool, error) {
	reviews, err := r.Pulls.Reviews(ctx, w.Item.Repo, w.PR)
	if err != nil {
		return false, err
	}
	for _, rv := range reviews {
		if strings.EqualFold(rv.Author, reviewer) && rv.CommitID == head &&
			(rv.State == reviewApproved || rv.State == reviewChangesRequested) {
			return true, nil
		}
	}
	return false, nil
}
