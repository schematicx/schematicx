package run

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
)

// reviewDismissed is the state GitHub gives a review once it is dismissed, an approval as much as requested changes.
const reviewDismissed = "DISMISSED"

// githubApproval is what the latest reviews on GitHub say of one name of an exit's approved.
type githubApproval int

const (
	approvalMissing githubApproval = iota
	approvalGiven
	// approvalChangesAtHead is changes requested on the PR's head, which the factory has to act on.
	approvalChangesAtHead
)

// githubApprovers are the names of approved that approve on GitHub rather than through review_pr: the outside
// reviewers config.yaml names, and person.
func (r *Runner) githubApprovers(approved []string) []string {
	var names []string
	for _, name := range approved {
		if _, outside := r.OutsideReviewers[name]; outside || name == definition.PersonApprover {
			names = append(names, name)
		}
	}
	return names
}

func (r *Runner) isOutsideReviewer(login string) bool {
	for _, l := range r.OutsideReviewers {
		if strings.EqualFold(l, login) {
			return true
		}
	}
	return false
}

// judgeApprovals judges each of names on reviews of a PR whose head is headSHA: an outside reviewer by its login's
// latest verdict, on any commit, and person by the latest verdicts of the logins trust lets start work but the token's
// own and the outside reviewers'. It returns the names that have not approved and those that requested changes on the
// head, each in names' order.
func (r *Runner) judgeApprovals(reviews []github.Review, headSHA string, names []string, trust *github.Trust) (
	missing, changed []string,
) {
	for _, name := range names {
		counts := func(login string) bool { return strings.EqualFold(login, r.OutsideReviewers[name]) }
		if name == definition.PersonApprover {
			counts = func(login string) bool {
				return trust.MayStart(login) && !strings.EqualFold(login, trust.TokenLogin()) && !r.isOutsideReviewer(login)
			}
		}
		switch approvalOf(reviews, headSHA, counts) {
		case approvalGiven:
		case approvalChangesAtHead:
			changed = append(changed, name)
		case approvalMissing:
			missing = append(missing, name)
		}
	}
	return missing, changed
}

// approvalOf judges the latest verdict of each login counts passes, as verdictOf does, but an approval of any commit
// counts and a dismissed review is a verdict that approves nothing, so an approval GitHub dismissed counts no more.
func approvalOf(reviews []github.Review, headSHA string, counts func(login string) bool) githubApproval {
	latest := map[string]github.Review{}
	for _, rv := range reviews {
		if rv.State != reviewApproved && rv.State != reviewChangesRequested && rv.State != reviewDismissed {
			continue
		}
		if rv.Author != "" && counts(rv.Author) {
			latest[strings.ToLower(rv.Author)] = rv
		}
	}
	approval, changesEarlier := approvalMissing, false
	for _, rv := range latest {
		switch {
		case rv.State == reviewChangesRequested && rv.CommitID == headSHA:
			return approvalChangesAtHead
		case rv.State == reviewChangesRequested:
			changesEarlier = true
		case rv.State == reviewApproved:
			approval = approvalGiven
		}
	}
	if changesEarlier {
		return approvalMissing
	}
	return approval
}

// approverName is how a line names name of approved.
func approverName(name string) string {
	if name == definition.PersonApprover {
		return "a trusted person"
	}
	return name
}

// unmetGitHubApprovals judges the names of approved that approve on GitHub against the work item's PR: changed is a
// line for each that requested changes on its head, or one line saying why they could not be judged, and missing a
// line for each that has not approved yet, which the factory waits for rather than acts on.
func (s ToolSet) unmetGitHubApprovals(ctx context.Context, approved []string) (changed, missing []string, err error) {
	names := s.runner.githubApprovers(approved)
	if len(names) == 0 {
		return nil, nil, nil
	}
	number, _, err := s.runner.Store.PullRequest(ctx, s.run.ID)
	if err != nil {
		return nil, nil, err
	}
	if number == 0 {
		return []string{"- the work item has no pull request, so approvals on GitHub cannot be read"}, nil, nil
	}
	if s.runner.Pulls == nil {
		return []string{fmt.Sprintf("- pull request #%d cannot be read, as no GitHub client is set up", number)}, nil,
			nil
	}
	var trust *github.Trust
	if slices.Contains(names, definition.PersonApprover) {
		if s.runner.Trust != nil {
			trust = s.runner.Trust.Resolved(s.githubCtx(ctx))
		}
		if trust.TokenLogin() == "" {
			return []string{"- the token's own login could not be read, so a person's approval cannot be told apart " +
				"from the factory's own; no condition counts as met. Call finish again"}, nil, ctx.Err()
		}
	}
	pr, err := s.runner.Pulls.PullRequest(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		line, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("pull request #%d", number))
		return []string{line}, nil, err
	}
	reviews, err := s.runner.Pulls.Reviews(s.githubCtx(ctx), s.run.Repo, number)
	if err != nil {
		line, err := s.unreadOnGitHub(ctx, err, fmt.Sprintf("the reviews of pull request #%d", number))
		return []string{line}, nil, err
	}
	missingNames, changedNames := s.runner.judgeApprovals(reviews, pr.HeadSHA, names, trust)
	for _, name := range changedNames {
		changed = append(changed, fmt.Sprintf("- %s requested changes on pull request #%d's head %s", approverName(name),
			number, pr.HeadSHA))
	}
	for _, name := range missingNames {
		missing = append(missing, fmt.Sprintf("- %s has not approved pull request #%d on GitHub", approverName(name),
			number))
	}
	return changed, missing, nil
}

// approvalsOver reports whether w, a hold for the approvals on GitHub its exit requires, is over: every one of them is
// in, or one requested changes on pr's head. An exit that no longer requires any ends it too, so its agent decides
// again. A failed read is not over.
func (r *Runner) approvalsOver(ctx context.Context, w Wait, pr github.PullRequest, log *slog.Logger) (EventData, bool) {
	var approved []string
	if _, st, found := r.findStation(w.Item.Factory, w.Item.Station); found {
		if requires := st.Next.ExitRequires(w.Outcome); requires != nil {
			approved = requires.Approved
		}
	}
	names := r.githubApprovers(approved)
	if len(names) == 0 {
		return r.event(EventApproved, w), true
	}
	var trust *github.Trust
	if slices.Contains(names, definition.PersonApprover) {
		var known bool
		if trust, known = r.resolvedTrust(ctx, log); !known {
			return EventData{}, false
		}
	}
	reviews, err := r.Pulls.Reviews(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read reviews of a waiting work item's PR", "err", err)
		return EventData{}, false
	}
	missing, changed := r.judgeApprovals(reviews, pr.HeadSHA, names, trust)
	switch {
	case len(changed) > 0:
		return r.event(EventChangesRequested, w), true
	case len(missing) == 0:
		return r.event(EventApproved, w), true
	}
	return EventData{}, false
}
