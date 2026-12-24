package run

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/repoyaml"
)

// askReviewersAgain posts the review_request comment of each repo's .factory/repo.yaml on the PR of a wait held for
// approval whose reviewer has given no verdict on the PR's head, once every has passed since its last request, or
// since the hold began before the first. A reviewer such as CodeRabbit refuses a review at its rate limit and never
// asks itself again, so a pass posts at most one request per repo, only once every has passed since the repo's latest
// request on any hold, ended ones too. It goes to the due hold asked longest ago, a hold never asked counting from when
// it began, so the oldest hold is asked first and the others take their turns. Each repo's file is read from its
// default branch once per call. The request is recorded before it is posted, so a crash between the two loses one
// request rather than posting it twice.
func (r *Runner) askReviewersAgain(ctx context.Context, waits []Wait) {
	if r.Pulls == nil {
		return
	}
	for _, held := range heldForApprovalByRepo(waits) {
		repo := held[0].Item.Repo
		request := r.reviewRequestOf(ctx, repo)
		if request == nil {
			continue
		}
		latest, found, err := r.Store.LatestReviewRequest(ctx, repo)
		if err != nil {
			r.Logger.Error("read a repo's latest review request; no request this pass", "repo", repo, "err", err)
			continue
		}
		now := r.now()
		if found && now.Sub(latest) < request.Every {
			continue
		}
		for _, h := range r.byLastAsked(ctx, held) {
			if now.Sub(h.lastAsked) >= request.Every && r.askReviewerAgain(ctx, h.Wait, *request) {
				break
			}
		}
	}
}

// heldForApprovalByRepo groups the waits held for approval on a PR by repo, compared case-insensitively, the groups
// ordered by repo.
func heldForApprovalByRepo(waits []Wait) [][]Wait {
	byRepo := map[string][]Wait{}
	for _, w := range waits {
		if (w.WaitFor != WaitPersonApproval && w.WaitFor != WaitGitHubApprovals) || w.PR == 0 {
			continue
		}
		repo := strings.ToLower(w.Item.Repo)
		byRepo[repo] = append(byRepo[repo], w)
	}
	groups := make([][]Wait, 0, len(byRepo))
	for _, repo := range slices.Sorted(maps.Keys(byRepo)) {
		groups = append(groups, byRepo[repo])
	}
	return groups
}

// askedHold is a wait held for approval and when its reviewer was last asked, when its hold began before the first.
type askedHold struct {
	Wait
	lastAsked time.Time
}

// byLastAsked is held ordered by when each was last asked, then by when its hold began, then by work item. A hold whose
// requests cannot be read is logged and left out.
func (r *Runner) byLastAsked(ctx context.Context, held []Wait) []askedHold {
	asked := make([]askedHold, 0, len(held))
	for _, w := range held {
		posted, err := r.Store.ReviewRequests(ctx, w.RunID)
		if err != nil {
			r.Logger.Error("read the review requests of a held work item", "work_item", w.Item.Ref(), "err", err)
			continue
		}
		last := w.HeldAt
		if len(posted) > 0 {
			last = posted[len(posted)-1]
		}
		asked = append(asked, askedHold{Wait: w, lastAsked: last})
	}
	slices.SortFunc(asked, func(a, b askedHold) int {
		return cmp.Or(a.lastAsked.Compare(b.lastAsked), a.HeldAt.Compare(b.HeldAt),
			cmp.Compare(a.Item.Letter, b.Item.Letter), cmp.Compare(a.Item.Number, b.Item.Number))
	})
	return asked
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

// askReviewerAgain posts request's comment on w's PR when it is open and the reviewer has given no verdict on its head,
// and reports whether it recorded a request, posted or only tried.
func (r *Runner) askReviewerAgain(ctx context.Context, w Wait, request repoyaml.ReviewRequest) bool {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR, "reviewer", request.Reviewer)
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a held work item for a review request", "err", err)
		return false
	}
	if pr.State != "open" {
		return false
	}
	reviewed, err := r.reviewedHead(ctx, w, request.Reviewer, pr.HeadSHA)
	if err != nil {
		log.Error("read reviews of a held work item's PR for a review request", "err", err)
		return false
	}
	if reviewed {
		return false
	}
	if err := r.Store.AddReviewRequest(ctx, w.RunID, w.Item.Repo, r.now()); err != nil {
		log.Error("record a review request; nothing is posted", "err", err)
		return false
	}
	if err := r.Pulls.CreateComment(ctx, w.Item.Repo, w.PR, request.Comment); err != nil {
		log.Error("post a review request; it counts as tried", "err", err)
		return true
	}
	log.Info("asked the reviewer again to review a held work item's PR")
	return true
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
