package run

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// The kinds of a pull request's reviewer.
const (
	ReviewerAgent  = "agent"
	ReviewerApp    = "app"
	ReviewerPerson = "person"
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

// PullRequestReviews gives one entry for each reviewer of pr, from its requested reviewers and its reviews (oldest
// first): requested while a request is open, even after an earlier review; else the latest of their approval,
// requested changes or dismissal, which a later comment does not replace; else commented. Pending reviews, the
// author's own and, for a merged pr, those submitted after its merge are left out. A login of known's Agents is an agent; a bot is an app, by its name in known's Apps when
// it has one; anyone else is a person by login, also one known's Apps names; logins compare without case. Agents come
// first, then apps, then people; each kind in known's order, then GitHub's: the requested reviewers, then the others in the order they first reviewed.
func PullRequestReviews(pr github.PullRequest, reviews []github.Review, known ConfiguredReviewers) []PullRequestReview {
	var out []PullRequestReview
	index := map[string]int{}
	add := func(user github.User) int {
		key := strings.ToLower(user.Login)
		if i, ok := index[key]; ok {
			return i
		}
		kind, name := ReviewerPerson, user.Login
		switch {
		case knownName(known.Agents, user.Login) != "":
			kind, name = ReviewerAgent, knownName(known.Agents, user.Login)
		case !user.IsBot && !strings.HasSuffix(strings.ToLower(user.Login), "[bot]"):
		case knownName(known.Apps, user.Login) != "":
			kind, name = ReviewerApp, knownName(known.Apps, user.Login)
		default:
			kind, name = ReviewerApp, strings.TrimSuffix(user.Login, "[bot]")
		}
		index[key] = len(out)
		out = append(out, PullRequestReview{Login: user.Login, Name: name, Kind: kind, Avatar: user.AvatarURL})
		return len(out) - 1
	}
	isAuthor := func(login string) bool { return pr.Author.Login != "" && strings.EqualFold(login, pr.Author.Login) }
	for _, user := range pr.RequestedReviewers {
		if user.Login != "" && !isAuthor(user.Login) {
			out[add(user)].State = ReviewRequested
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
		if out[i].State == ReviewRequested || state == ReviewCommented && out[i].State != "" && out[i].State != ReviewCommented {
			continue
		}
		out[i].State, out[i].At = state, at
	}
	slices.SortStableFunc(out, func(a, b PullRequestReview) int {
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
	case ReviewerAgent:
		return 0
	case ReviewerApp:
		return 1
	}
	return 2
}

// knownPlace is where review stands among known's reviewers of its kind, after them all when known has none of it.
func knownPlace(known ConfiguredReviewers, review PullRequestReview) int {
	list := known.Apps
	if review.Kind == ReviewerAgent {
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
func (r *Runner) configuredReviewers(ctx context.Context) ConfiguredReviewers {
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

// recordPullRequest stores the title, size and reviewers of pr, the PR in repo of the work item ref and run runID, and
// tells the page when it stored any. The reviewers of a merged pr are final, kept by later reads. It reports whether it
// stored all of them; a failed read or write is logged and keeps what was stored.
func (r *Runner) recordPullRequest(ctx context.Context, runID int64, repo, ref string, pr github.PullRequest,
	log *slog.Logger,
) bool {
	detailsErr := r.Store.SetPullRequestDetails(ctx, runID, pr.Title, pr.Additions, pr.Deletions)
	if detailsErr != nil {
		log.Error("record the title and size of a work item's PR", "err", detailsErr)
	}
	reviewsStored := r.recordReviews(ctx, ctx, runID, repo, pr, pr.Merged, log)
	if detailsErr == nil || reviewsStored {
		r.Events.Changed(ref)
	}
	return detailsErr == nil && reviewsStored
}

// recordReviews reads the reviews of pr in repo from GitHub within readCtx and stores its reviewers for run runID
// within storeCtx, reporting whether it stored them. Reviewers stored as final, such as those of a merged pr, stay:
// later reads do not change them. A failed read or write is logged and keeps the stored ones.
func (r *Runner) recordReviews(readCtx, storeCtx context.Context, runID int64, repo string, pr github.PullRequest,
	final bool, log *slog.Logger,
) bool {
	reviews, err := r.Pulls.Reviews(readCtx, repo, pr.Number)
	if err != nil {
		log.Error("read the reviews of a work item's PR; the stored reviewers stay", "err", err)
		return false
	}
	stored, err := r.Store.SetPullRequestReviews(storeCtx, runID, PullRequestReviews(pr, reviews,
		r.configuredReviewers(readCtx)), final)
	if err != nil {
		log.Error("record the reviewers of a work item's PR", "err", err)
		return false
	}
	return stored
}

// closedRead is the last read of an ended work item's PR that found it closed or missing.
const closedRead = "closed"

// refreshPullRequests reads the PR of every work item that no wait holds, so its reviewers show on the next pass at
// any station or after the end, as CheckWaits reads the waiting ones. A failed read is logged and keeps what was stored.
func (r *Runner) refreshPullRequests(ctx context.Context) error {
	if r.Pulls == nil {
		return nil
	}
	prs, err := r.Store.UnwaitedPullRequests(ctx)
	if err != nil {
		return fmt.Errorf("refresh PRs: %w", err)
	}
	openByRepo := map[string]map[int]github.PullRequest{}
	for _, p := range prs {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref := workitem.Ref(p.Letter, p.Number)
		log := r.Logger.With("work_item", ref, "pr", p.PR)
		if p.Ended {
			r.refreshEndedPullRequest(ctx, p, ref, openByRepo, log)
			continue
		}
		pr, err := r.Pulls.PullRequest(ctx, p.Repo, p.PR)
		if err != nil {
			log.Error("read the PR of a work item; its stored details stay", "err", err)
			continue
		}
		r.recordPullRequest(ctx, p.RunID, p.Repo, ref, pr, log)
	}
	return nil
}

// refreshEndedPullRequest reads the PR p of an ended work item only when GitHub's open PRs of its repo, listed once a
// pass into openByRepo, show it changed since the last read, or once after it left that list: ended work items pile
// up, and their abandoned PRs must not cost GitHub calls on every pass. A reopened PR shows in the list again.
func (r *Runner) refreshEndedPullRequest(ctx context.Context, p UnwaitedPullRequest, ref string,
	openByRepo map[string]map[int]github.PullRequest, log *slog.Logger,
) {
	open, listed := openByRepo[p.Repo]
	if !listed {
		pulls, err := r.Pulls.ListOpenPullRequests(ctx, p.Repo)
		if err != nil {
			log.Error("list the open PRs of an ended work item's repo; its stored details stay", "err", err)
		} else {
			open = make(map[int]github.PullRequest, len(pulls))
			for _, pull := range pulls {
				open[pull.Number] = pull
			}
		}
		openByRepo[p.Repo] = open
	}
	if open == nil {
		return
	}
	if pull, isOpen := open[p.PR]; isOpen && pull.UpdatedAt == p.LastRead || !isOpen && p.LastRead == closedRead {
		return
	}
	lastRead := closedRead
	pr, err := r.Pulls.PullRequest(ctx, p.Repo, p.PR)
	switch {
	case errors.Is(err, github.ErrNoSuchPullRequest):
		log.Warn("the PR of an ended work item is not on GitHub; it is read again once it is open", "err", err)
	case err != nil:
		log.Error("read the PR of a work item; its stored details stay", "err", err)
		return
	case !r.recordPullRequest(ctx, p.RunID, p.Repo, ref, pr, log):
		return
	case pr.State == "open":
		lastRead = pr.UpdatedAt
	}
	if err := r.Store.SetPullRequestLastRead(ctx, p.RunID, lastRead); err != nil {
		log.Error("record the last read of an ended work item's PR", "err", err)
	}
}
