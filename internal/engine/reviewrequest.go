package engine

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/repoyaml"
)

// askReviewersAgain posts the review_request comment of each repo's .factory/repo.yaml on the PR of a wait held for
// approval whose reviewer has given no verdict on the PR's head, once every has passed since its last request, or since
// the hold began before the first, until the hold got its tries. The tries and every the file names now apply to holds
// already asked too, and are recorded on them, so the page judges a hold spent as the engine does. A reviewer such as
// CodeRabbit refuses a review at its rate limit and never asks itself again, so a pass posts at most one request per
// repo, only once every has passed since the repo's latest request on any hold, ended ones too. It goes to the due hold
// asked longest ago, a hold never asked counting from when it began, so the oldest hold is asked first and the others
// take their turns. A hold whose PR conflicts with its base is passed over without counting as a try, and the pass's
// request goes to the next due hold. Each repo's file is read from its default branch once per call. The request is recorded before it
// is posted, so a crash between the two loses one request rather than posting it twice. A hold that got its tries is
// watched for the PR's head and the reviewer's verdict on it instead, both recorded once seen, so a verdict on the head
// ends the wait for a person and a new head without one brings it back. Once the engine is paused it posts
// nothing more.
func (r *Engine) askReviewersAgain(ctx context.Context, waits []factory.Wait) {
	if r.Pulls == nil {
		return
	}
	for _, held := range heldForApprovalByRepo(waits) {
		repo := held[0].Item.Repo
		request := r.reviewRequestOf(ctx, repo)
		if request == nil {
			continue
		}
		askings, err := r.Store.ReviewAskings(ctx, runIDs(held))
		if err != nil {
			r.Logger.Error("read the review requests of a repo's held work items; no request this pass", "repo", repo,
				"err", err)
			continue
		}
		var due []askedHold
		for _, w := range held {
			asking, asked := askings[w.RunID]
			if asked && (asking.Tries != request.Tries || asking.Every != request.Every) {
				if err := r.Store.SetReviewLimits(ctx, w.RunID, request.Tries, request.Every); err != nil {
					r.Logger.Error("record a repo's review request limits on a held work item; no request this pass",
						"work_item", w.Item.Ref(), "err", err)
					continue
				}
				asking.Tries, asking.Every = request.Tries, request.Every
				r.Events.Changed(w.Item.Ref())
			}
			switch {
			case asked && asking.SpentTries():
				r.watchSilentReviewer(ctx, w, asking)
			case asked:
				due = append(due, askedHold{Wait: w, lastAsked: asking.LastAsked})
			default:
				due = append(due, askedHold{Wait: w, lastAsked: w.HeldAt})
			}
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
		for _, h := range byLastAsked(due) {
			if _, paused := r.Paused(); paused {
				return
			}
			if now.Sub(h.lastAsked) >= request.Every && r.askReviewerAgain(ctx, h.Wait, *request) {
				break
			}
		}
	}
}

func runIDs(waits []factory.Wait) []int64 {
	ids := make([]int64, len(waits))
	for i, w := range waits {
		ids[i] = w.RunID
	}
	return ids
}

// watchSilentReviewer records the head of w's open PR when it differs from asking's, and the reviewer's verdict on it
// once given.
func (r *Engine) watchSilentReviewer(ctx context.Context, w factory.Wait, asking factory.ReviewAsking) {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR, "reviewer", asking.Reviewer)
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a held work item whose review requests are spent", "err", err)
		return
	}
	if pr.State != "open" || (asking.Reviewed && pr.HeadSHA == asking.Head) {
		return
	}
	changed := false
	defer func() {
		if changed {
			r.Events.Changed(w.Item.Ref())
		}
	}()
	if pr.HeadSHA != asking.Head {
		if err := r.Store.SetReviewHead(ctx, w.RunID, pr.HeadSHA); err != nil {
			log.Error("record the head of a held work item whose review requests are spent", "err", err)
			return
		}
		changed = true
	}
	reviewed, err := r.reviewedHead(ctx, w, asking.Reviewer, pr.HeadSHA)
	if err != nil {
		log.Error("read reviews of a held work item whose review requests are spent", "err", err)
		return
	}
	if !reviewed {
		return
	}
	if err := r.Store.AddReviewerVerdict(ctx, w.RunID, asking.Reviewer, pr.HeadSHA, r.now()); err != nil {
		log.Error("record the reviewer's verdict on a held work item whose review requests are spent", "err", err)
		return
	}
	changed = true
}

// heldForApprovalByRepo groups the waits held for approval on a PR by repo, compared case-insensitively, the groups
// ordered by repo.
func heldForApprovalByRepo(waits []factory.Wait) [][]factory.Wait {
	byRepo := map[string][]factory.Wait{}
	for _, w := range waits {
		if (w.WaitFor != factory.WaitPersonApproval && w.WaitFor != factory.WaitGitHubApprovals) || w.PR == 0 {
			continue
		}
		repo := strings.ToLower(w.Item.Repo)
		byRepo[repo] = append(byRepo[repo], w)
	}
	groups := make([][]factory.Wait, 0, len(byRepo))
	for _, repo := range slices.Sorted(maps.Keys(byRepo)) {
		groups = append(groups, byRepo[repo])
	}
	return groups
}

// askedHold is a wait held for approval and when its reviewer was last asked, when its hold began before the first.
type askedHold struct {
	factory.Wait
	lastAsked time.Time
}

// byLastAsked is held ordered by when each was last asked, then by when its hold began, then by work item.
func byLastAsked(held []askedHold) []askedHold {
	slices.SortFunc(held, func(a, b askedHold) int {
		return cmp.Or(a.lastAsked.Compare(b.lastAsked), a.HeldAt.Compare(b.HeldAt),
			cmp.Compare(a.Item.Letter, b.Item.Letter), cmp.Compare(a.Item.Number, b.Item.Number))
	})
	return held
}

// reviewRequestOf is the review_request of repo's .factory/repo.yaml on its default branch, nil when the file is
// missing, names none, or cannot be read or parsed, which is logged.
func (r *Engine) reviewRequestOf(ctx context.Context, repo string) *repoyaml.ReviewRequest {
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

// askReviewerAgain posts request's comment on w's PR when it is open, has no conflict with its base (unknown
// mergeability is none), and the reviewer has given no verdict on its head, and reports whether it recorded a request, posted or only tried. The request is recorded and posted inside Admit, so
// none is posted once Pause has returned.
func (r *Engine) askReviewerAgain(ctx context.Context, w factory.Wait, request repoyaml.ReviewRequest) bool {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR, "reviewer", request.Reviewer)
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a held work item for a review request", "err", err)
		return false
	}
	// A PR that conflicts with its base cannot merge, so a review of it would spend one of the repo's limited requests.
	if pr.State != "open" || hasConflicts(pr) {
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
	post := factory.ReviewRequestPost{
		HeldAt: w.HeldAt, Repo: w.Item.Repo, Reviewer: request.Reviewer, Tries: request.Tries, Every: request.Every,
		At: r.now(),
	}
	var postErr error
	admitted, err := r.Admit(func() error {
		if err := r.Store.AddReviewRequest(ctx, w.RunID, post); err != nil {
			return err
		}
		postErr = r.Pulls.CreateComment(ctx, w.Item.Repo, w.PR, request.Comment)
		return nil
	})
	if errors.Is(err, factory.ErrHoldEnded) {
		log.Info("the hold ended before its review request was recorded; nothing is posted")
		return false
	}
	if err != nil {
		log.Error("record a review request; nothing is posted", "err", err)
		return false
	}
	if !admitted {
		log.Info("the factory was paused before the review request was recorded; nothing is posted")
		return false
	}
	if postErr != nil {
		log.Error("post a review request; it counts as tried", "err", postErr)
		return true
	}
	log.Info("asked the reviewer again to review a held work item's PR")
	return true
}

// reviewedHead reports whether reviewer approved or requested changes on head of w's PR.
func (r *Engine) reviewedHead(ctx context.Context, w factory.Wait, reviewer, head string) (bool, error) {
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
