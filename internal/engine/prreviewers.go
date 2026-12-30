package engine

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

// KnownReviewer is a reviewer the configuration names: its name there and its GitHub login.
type KnownReviewer struct {
	Name  string
	Login string
}

// ConfiguredReviewers are the reviewers the configuration names, each list in the configuration's order: Agents are
// the factory's identities, Apps the outside reviewers.
type ConfiguredReviewers struct {
	Agents []KnownReviewer
	Apps   []KnownReviewer
}

// PullRequestReviews gives one entry for each reviewer of pr, from its requested reviewers and its reviews (oldest
// first): requested while a request is open, even after an earlier review; else the latest of their approval,
// requested changes or dismissal, which a later comment does not replace; else commented. Pending reviews, the
// author's own and, for a merged pr, those submitted after its merge are left out. A login of known's Agents is an agent; a bot is an app, by its name in known's Apps when
// it has one; anyone else is a person by login, also one known's Apps names; logins compare without case. Agents come
// first, then apps, then people; each kind in known's order, then GitHub's: the requested reviewers, then the others in the order they first reviewed.
func PullRequestReviews(pr github.PullRequest, reviews []github.Review, known ConfiguredReviewers) []factory.PullRequestReview {
	var out []factory.PullRequestReview
	index := map[string]int{}
	add := func(user github.User) int {
		key := strings.ToLower(user.Login)
		if i, ok := index[key]; ok {
			return i
		}
		kind, name := factory.ReviewerPerson, user.Login
		switch {
		case knownName(known.Agents, user.Login) != "":
			kind, name = factory.ReviewerAgent, knownName(known.Agents, user.Login)
		case !user.IsBot && !strings.HasSuffix(strings.ToLower(user.Login), "[bot]"):
		case knownName(known.Apps, user.Login) != "":
			kind, name = factory.ReviewerApp, knownName(known.Apps, user.Login)
		default:
			kind, name = factory.ReviewerApp, strings.TrimSuffix(user.Login, "[bot]")
		}
		index[key] = len(out)
		out = append(out, factory.PullRequestReview{Login: user.Login, Name: name, Kind: kind, Avatar: user.AvatarURL})
		return len(out) - 1
	}
	isAuthor := func(login string) bool { return pr.Author.Login != "" && strings.EqualFold(login, pr.Author.Login) }
	for _, user := range pr.RequestedReviewers {
		if user.Login != "" && !isAuthor(user.Login) {
			out[add(user)].State = factory.ReviewRequested
		}
	}
	for _, rv := range reviews {
		state := reviewState(rv.State)
		at := submittedAt(rv.SubmittedAt)
		if rv.Author == "" || isAuthor(rv.Author) || state == "" || !pr.MergedAt.IsZero() && at.After(pr.MergedAt) {
			continue
		}
		i := add(github.User{Login: rv.Author, AvatarURL: rv.AuthorAvatarURL, IsBot: rv.AuthorIsBot})
		if rv.AuthorAvatarURL != "" {
			out[i].Avatar = rv.AuthorAvatarURL
		}
		if out[i].State == factory.ReviewRequested || state == factory.ReviewCommented && out[i].State != "" && out[i].State != factory.ReviewCommented {
			continue
		}
		out[i].State, out[i].At = state, at
	}
	slices.SortStableFunc(out, func(a, b factory.PullRequestReview) int {
		return cmp.Or(cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)),
			cmp.Compare(knownPlace(known, a), knownPlace(known, b)))
	})
	return out
}

// knownName is the name of the reviewer of list whose login is login, compared without case, "" when none is.
func knownName(list []KnownReviewer, login string) string {
	for _, k := range list {
		if strings.EqualFold(k.Login, login) {
			return k.Name
		}
	}
	return ""
}

func kindRank(kind string) int {
	switch kind {
	case factory.ReviewerAgent:
		return 0
	case factory.ReviewerApp:
		return 1
	}
	return 2
}

// knownPlace is where review stands among known's reviewers of its kind, after them all when known has none of it.
func knownPlace(known ConfiguredReviewers, review factory.PullRequestReview) int {
	list := known.Apps
	if review.Kind == factory.ReviewerAgent {
		list = known.Agents
	}
	for i, k := range list {
		if strings.EqualFold(k.Login, review.Login) {
			return i
		}
	}
	return len(list)
}

// configuredReviewers are the identities whose login is known and the outside reviewers, each in config.yaml's order.
func (r *Engine) configuredReviewers(ctx context.Context) ConfiguredReviewers {
	var known ConfiguredReviewers
	for _, name := range inOrder(r.IdentityOrder, r.Posters) {
		if login := r.Posters[name].IdentityLogin(ctx); login != "" {
			known.Agents = append(known.Agents, KnownReviewer{Name: name, Login: login})
		}
	}
	for _, name := range inOrder(r.OutsideReviewerOrder, r.OutsideReviewers) {
		known.Apps = append(known.Apps, KnownReviewer{Name: name, Login: r.OutsideReviewers[name]})
	}
	return known
}

// inOrder gives the names of named in order's order, then any order leaves out sorted.
func inOrder[V any](order []string, named map[string]V) []string {
	var names []string
	for _, name := range order {
		if _, ok := named[name]; ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// reviewState is the reviewer state a submitted review of GitHub's state gives, "" for a pending or unknown one.
func reviewState(state string) string {
	switch state {
	case "APPROVED":
		return factory.ReviewApproved
	case "CHANGES_REQUESTED":
		return factory.ReviewChangesRequested
	case "DISMISSED":
		return factory.ReviewDismissed
	case "COMMENTED":
		return factory.ReviewCommented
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

// recordPullRequest stores the title, size and reviewers of pr, the PR in repo of the work item ref and run runID, and
// tells the page when it stored any. It returns the reviews of pr it read, and read false when they could not be read.
// The reviewers of a merged pr are final, kept by later reads. An ended work item's stay as they are. A failed read or
// write is logged and keeps what was stored.
func (r *Engine) recordPullRequest(ctx context.Context, runID int64, repo, ref string, pr github.PullRequest,
	log *slog.Logger,
) (reviews []github.Review, read bool) {
	detailsErr := r.Store.SetPullRequestDetails(ctx, runID, pr.Title, pr.Additions, pr.Deletions)
	if detailsErr != nil {
		log.Error("record the title and size of a work item's PR", "err", detailsErr)
	}
	reviews, err := r.Pulls.Reviews(ctx, repo, pr.Number)
	if err != nil {
		log.Error("read the reviews of a work item's PR; the stored reviewers stay", "err", err)
	}
	reviewsStored := err == nil && r.storeReviews(ctx, ctx, runID, pr, reviews, false, log)
	if detailsErr == nil || reviewsStored {
		r.Events.Changed(ref)
	}
	return reviews, err == nil
}

// recordReviews reads the reviews of pr in repo from GitHub within readCtx and stores its reviewers for run runID
// within storeCtx, as storeReviews does, reporting whether it stored them. A failed read is logged and keeps the
// stored ones.
func (r *Engine) recordReviews(readCtx, storeCtx context.Context, runID int64, repo string, pr github.PullRequest,
	atMerge bool, log *slog.Logger,
) bool {
	reviews, err := r.Pulls.Reviews(readCtx, repo, pr.Number)
	if err != nil {
		log.Error("read the reviews of a work item's PR; the stored reviewers stay", "err", err)
		return false
	}
	return r.storeReviews(readCtx, storeCtx, runID, pr, reviews, atMerge, log)
}

// storeReviews stores the reviewers reviews of pr give for run runID within storeCtx, reporting whether it stored
// them; the identities' logins are read within readCtx. Those of a merged pr are stored as final, and later reads do
// not change them. An ended work item's stay, unless atMerge says pr is the merge the factory just made. A failed
// write is logged and keeps the stored ones.
func (r *Engine) storeReviews(readCtx, storeCtx context.Context, runID int64, pr github.PullRequest,
	reviews []github.Review, atMerge bool, log *slog.Logger,
) bool {
	reviewers := PullRequestReviews(pr, reviews, r.configuredReviewers(readCtx))
	var stored bool
	var err error
	if atMerge {
		stored, err = r.Store.SetMergedPullRequestReviews(storeCtx, runID, reviewers)
	} else {
		stored, err = r.Store.SetPullRequestReviews(storeCtx, runID, reviewers, pr.Merged)
	}
	if err != nil {
		log.Error("record the reviewers of a work item's PR", "err", err)
		return false
	}
	return stored
}

// refreshPullRequests reads the PR of every work item that no wait holds, so its reviewers show on the next pass at
// any station, as CheckWaits reads the waiting ones, other than those of the work items in read, whose PR the pass
// read already. An ended work item's PR is not read, also when it ended during the pass: its last reviewers read stay.
// A failed read is logged and keeps what was stored.
func (r *Engine) refreshPullRequests(ctx context.Context, read map[string]bool) error {
	if r.Pulls == nil {
		return nil
	}
	prs, err := r.Store.UnwaitedPullRequests(ctx)
	if err != nil {
		return fmt.Errorf("refresh PRs: %w", err)
	}
	for _, p := range prs {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref := factory.Ref(p.Letter, p.Number)
		if read[ref] {
			continue
		}
		log := r.Logger.With("work_item", ref, "pr", p.PR)
		// The list may be stale by now: a work item ended or held since is no longer read.
		followed, err := r.Store.PullRequestFollowed(ctx, p.RunID)
		if err != nil {
			log.Error("check a work item's PR is still followed; it is not read", "err", err)
			continue
		}
		if !followed {
			continue
		}
		pr, err := r.Pulls.PullRequest(ctx, p.Repo, p.PR)
		if err != nil {
			log.Error("read the PR of a work item; its stored details stay", "err", err)
			continue
		}
		// It may have ended or been held while its PR was read, which leaves its reviews unread.
		if followed, err = r.Store.PullRequestFollowed(ctx, p.RunID); err != nil || !followed {
			if err != nil {
				log.Error("check a work item's PR is still followed; its reviews are not read", "err", err)
			}
			continue
		}
		r.recordPullRequest(ctx, p.RunID, p.Repo, ref, pr, log)
	}
	return nil
}
