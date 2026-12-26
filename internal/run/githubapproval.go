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
	// approvalOnEarlierCommit is an approval only of commits before the head, where one of the head is needed.
	approvalOnEarlierCommit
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

// personApproves reports whether a review by login is a person's: a login trust lets start work, which is no
// identity's, that is no outside reviewer's either. The token's own login is the caller's to leave out.
func (r *Runner) personApproves(trust *github.Trust) func(login string) bool {
	return func(login string) bool { return trust.MayStart(login) && !r.isOutsideReviewer(login) }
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
// own and the outside reviewers', where only an approval of the head counts. It returns the names that have not
// approved, those of them whose only approval is of an earlier commit, and those that requested changes on the head,
// each in names' order.
func (r *Runner) judgeApprovals(reviews []github.Review, headSHA string, names []string, trust *github.Trust) (
	missing, earlier, changed []string,
) {
	for _, name := range names {
		counts := func(login string) bool { return strings.EqualFold(login, r.OutsideReviewers[name]) }
		onHeadOnly := name == definition.PersonApprover
		if onHeadOnly {
			person := r.personApproves(trust)
			counts = func(login string) bool { return person(login) && !strings.EqualFold(login, trust.TokenLogin()) }
		}
		switch approvalOf(reviews, headSHA, counts, onHeadOnly) {
		case approvalGiven:
		case approvalChangesAtHead:
			changed = append(changed, name)
		case approvalOnEarlierCommit:
			missing = append(missing, name)
			earlier = append(earlier, name)
		case approvalMissing:
			missing = append(missing, name)
		}
	}
	return missing, earlier, changed
}

// approvalOf judges the latest verdict of each login counts passes, as verdictOf does, but a dismissed review is a
// verdict that approves nothing, so an approval GitHub dismissed counts no more. An approval of any commit counts,
// unless onHeadOnly, where one of an earlier commit only is approvalOnEarlierCommit.
func approvalOf(reviews []github.Review, headSHA string, counts func(login string) bool, onHeadOnly bool,
) githubApproval {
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
		case rv.State == reviewApproved && (!onHeadOnly || rv.CommitID == headSHA):
			approval = approvalGiven
		case rv.State == reviewApproved && approval != approvalGiven:
			approval = approvalOnEarlierCommit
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

// unmetGitHubApprovals judges names, of an exit's approved that approve on GitHub, against pr: changed is a line for
// each that requested changes on its head and missing a line for each that has not approved yet, or approved only an
// earlier commit where the head's approval is needed, which the factory waits for rather than acts on. On a merged pr
// an approval of an earlier commit counts, as merging by hand is the strongest approval. A failed read is a
// *githubUnreadError or *unknownTokenLoginError error.
func (s ToolSet) unmetGitHubApprovals(ctx context.Context, names []string, pr prOnGitHub) (changed, missing []string,
	err error,
) {
	if len(names) == 0 {
		return nil, nil, nil
	}
	var trust *github.Trust
	if slices.Contains(names, definition.PersonApprover) {
		if s.runner.Trust != nil {
			trust = s.runner.Trust.Resolved(s.githubCtx(ctx))
		}
		if trust.TokenLogin() == "" {
			return nil, nil, &unknownTokenLoginError{what: "a person's approval cannot be told apart from the factory's own"}
		}
	}
	reviews, err := s.runner.Pulls.Reviews(s.githubCtx(ctx), s.run.Repo, pr.number)
	if err != nil {
		return nil, nil, &githubUnreadError{what: fmt.Sprintf("the reviews of pull request #%d", pr.number), err: err}
	}
	missingNames, earlierNames, changedNames := s.runner.judgeApprovals(reviews, pr.head, names, trust)
	for _, name := range changedNames {
		changed = append(changed, fmt.Sprintf("- %s requested changes on pull request #%d's head %s", approverName(name),
			pr.number, pr.head))
	}
	for _, name := range missingNames {
		if slices.Contains(earlierNames, name) && pr.merged {
			continue
		}
		if slices.Contains(earlierNames, name) {
			missing = append(missing, fmt.Sprintf("- %s approved an earlier commit of pull request #%d, not its head %s: "+
				"the approval is needed again", approverName(name), pr.number, pr.head))
			continue
		}
		missing = append(missing, fmt.Sprintf("- %s has not approved pull request #%d on GitHub", approverName(name),
			pr.number))
	}
	return changed, missing, nil
}

// approvalsOver reports whether w, a hold for the approvals on GitHub its exit requires, is over: pr conflicts with its
// base, which no approval, failed read or unknown login hides, every one of them is in, or one requested changes on
// pr's head. An exit that no longer requires any ends it too, so its agent decides again. Unknown mergeability and a
// failed read are not over.
func (r *Runner) approvalsOver(ctx context.Context, w Wait, pr github.PullRequest, log *slog.Logger) (EventData, bool) {
	// GitHub will not merge a conflicting PR, so no approval can help the hold.
	if hasConflicts(pr) {
		return r.event(EventConflict, w), true
	}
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
	missing, _, changed := r.judgeApprovals(reviews, pr.HeadSHA, names, trust)
	switch {
	case len(changed) > 0:
		return r.event(EventChangesRequested, w), true
	case len(missing) == 0:
		return r.event(EventApproved, w), true
	}
	return EventData{}, false
}
