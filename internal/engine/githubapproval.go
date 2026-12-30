package engine

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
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
	// approvalOnEarlierCommitBesideChanges is approvalOnEarlierCommit while changes requested on an earlier commit
	// stand too, which a merge does not lift.
	approvalOnEarlierCommitBesideChanges
	// approvalChangesOnEarlierCommit is changes requested on an earlier commit that stand, which a new review lifts.
	approvalChangesOnEarlierCommit
)

// missingApproval is a name of approved that has not approved, and of what its reviews say instead.
type missingApproval struct {
	name string
	of   githubApproval
}

// githubApprovers are the names of approved that approve on GitHub rather than through review_pr: the outside
// reviewers config.yaml names, and person.
func (r *Engine) githubApprovers(approved []string) []string {
	var names []string
	for _, name := range approved {
		if _, outside := r.OutsideReviewers[name]; outside || name == factory.PersonApprover {
			names = append(names, name)
		}
	}
	return names
}

// personApproves reports whether a review by login is a person's: a login trust lets start work, which is no
// identity's, that is no outside reviewer's either. The token's own login is the caller's to leave out.
func (r *Engine) personApproves(trust *github.Trust) func(login string) bool {
	return func(login string) bool { return trust.MayStart(login) && !r.isOutsideReviewer(login) }
}

func (r *Engine) isOutsideReviewer(login string) bool {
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
// approved, with what their reviews say instead, and those that requested changes on the head, each in names' order.
func (r *Engine) judgeApprovals(reviews []github.Review, headSHA string, names []string, trust *github.Trust) (
	missing []missingApproval, changed []string,
) {
	for _, name := range names {
		counts := func(login string) bool { return strings.EqualFold(login, r.OutsideReviewers[name]) }
		onHeadOnly := name == factory.PersonApprover
		if onHeadOnly {
			person := r.personApproves(trust)
			counts = func(login string) bool { return person(login) && !strings.EqualFold(login, trust.TokenLogin()) }
		}
		switch of := approvalOf(reviews, headSHA, counts, onHeadOnly); of {
		case approvalGiven:
		case approvalChangesAtHead:
			changed = append(changed, name)
		case approvalMissing, approvalOnEarlierCommit, approvalOnEarlierCommitBesideChanges, approvalChangesOnEarlierCommit:
			missing = append(missing, missingApproval{name: name, of: of})
		}
	}
	return missing, changed
}

// approvalOf judges the latest verdict of each login counts passes, as verdictOf does, but a dismissed review is a
// verdict that approves nothing, so an approval GitHub dismissed counts no more. An approval of any commit counts,
// unless onHeadOnly, where one of an earlier commit only is approvalOnEarlierCommit. Changes requested on an earlier
// commit stand over any approval, as approvalChangesOnEarlierCommit.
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
	if changesEarlier && approval == approvalOnEarlierCommit {
		return approvalOnEarlierCommitBesideChanges
	}
	if changesEarlier {
		return approvalChangesOnEarlierCommit
	}
	return approval
}

// approverName is how a line names name of approved.
func approverName(name string) string {
	if name == factory.PersonApprover {
		return "a trusted person"
	}
	return name
}

// unmetGitHubApprovals judges names, of an exit's approved that approve on GitHub, against pr: changed is a line for
// each that requested changes on its head and missing a line for each that has not approved yet, or approved only an
// earlier commit where the head's approval is needed, or whose changes requested on an earlier commit stand, which the
// factory waits for rather than acts on. On a merged pr
// an approval of an earlier commit counts, as merging by hand is the strongest approval. A failed read is a
// *githubUnreadError or *unknownTokenLoginError error.
func (s ToolSet) unmetGitHubApprovals(ctx context.Context, names []string, pr prOnGitHub) (changed, missing []string,
	err error,
) {
	if len(names) == 0 {
		return nil, nil, nil
	}
	var trust *github.Trust
	if slices.Contains(names, factory.PersonApprover) {
		if s.engine.Trust != nil {
			trust = s.engine.Trust.Resolved(s.githubCtx(ctx))
		}
		if trust.TokenLogin() == "" {
			return nil, nil, &unknownTokenLoginError{what: "a person's approval cannot be told apart from the factory's own"}
		}
	}
	reviews, err := s.reviews(ctx, pr.number, pr.head)
	if err != nil {
		return nil, nil, &githubUnreadError{what: fmt.Sprintf("the reviews of pull request #%d", pr.number), err: err}
	}
	missingNames, changedNames := s.engine.judgeApprovals(reviews, pr.head, names, trust)
	for _, name := range changedNames {
		changed = append(changed, fmt.Sprintf("- %s requested changes on pull request #%d's head %s", approverName(name),
			pr.number, pr.head))
	}
	for _, m := range missingNames {
		switch {
		case m.of == approvalOnEarlierCommit && pr.merged:
		case m.of == approvalOnEarlierCommit:
			missing = append(missing, earlierApprovalLine(m.name, pr))
		case m.of == approvalOnEarlierCommitBesideChanges:
			missing = append(missing, earlierApprovalLine(m.name, pr), earlierChangesLine(m.name, pr))
		case m.of == approvalChangesOnEarlierCommit:
			missing = append(missing, earlierChangesLine(m.name, pr))
		default:
			missing = append(missing, fmt.Sprintf("- %s has not approved pull request #%d on GitHub",
				approverName(m.name), pr.number))
		}
	}
	return changed, missing, nil
}

// earlierApprovalLine says that name of approved approved only an earlier commit than pr's head.
func earlierApprovalLine(name string, pr prOnGitHub) string {
	return fmt.Sprintf("- %s approved an earlier commit of pull request #%d, not its head %s: the approval is needed again",
		approverName(name), pr.number, pr.head)
}

// earlierChangesLine says that changes requested on an earlier commit than pr's head stand for name of approved.
func earlierChangesLine(name string, pr prOnGitHub) string {
	return fmt.Sprintf("- %s requested changes on an earlier commit of pull request #%d; a new review is needed",
		approverName(name), pr.number)
}

// reviews are the reviews of the run's PR number at head: those the pass read at the same head, else read from GitHub,
// as reviews read before a push lack those given after it while an outside reviewer's approval counts on any commit.
func (s ToolSet) reviews(ctx context.Context, number int, head string) ([]github.Review, error) {
	if s.read != nil && s.read.read && s.read.pr == number && s.read.head == head {
		return s.read.reviews, nil
	}
	return s.engine.Pulls.Reviews(s.githubCtx(ctx), s.run.Repo, number)
}

// approvalsOver reports whether w, a hold for the approvals on GitHub its exit requires, is over: pr conflicts with its
// base, which no approval, failed read or unknown login hides, one requested changes on pr's head, the exit requires
// answered threads and a trusted reviewer left one open, or every approval is in. An exit that no longer requires any
// ends it too, so its agent decides again. The reviews are pass's, read again when the pass's read failed. Unknown
// mergeability, an unknown token login and a failed read, of the reviews or of the threads, are not over, also with
// every approval in.
func (r *Engine) approvalsOver(ctx context.Context, w factory.Wait, pr github.PullRequest, pass passReviews,
	log *slog.Logger,
) (factory.EventData, bool) {
	// GitHub will not merge a conflicting PR, so no approval can help the hold.
	if hasConflicts(pr) {
		return r.event(factory.EventConflict, w), true
	}
	var approved []string
	threadsAnswered := false
	if _, st, found := r.findStation(w.Item.Factory, w.Item.Station); found {
		if requires := st.Next.ExitRequires(w.Outcome); requires != nil {
			approved, threadsAnswered = requires.Approved, requires.ThreadsAnswered
		}
	}
	names := r.githubApprovers(approved)
	if len(names) == 0 {
		return r.event(factory.EventApproved, w), true
	}
	var trust *github.Trust
	if threadsAnswered || slices.Contains(names, factory.PersonApprover) {
		var known bool
		if trust, known = r.resolvedTrust(ctx, log); !known {
			return factory.EventData{}, false
		}
	}
	reviews, ok := r.reviewsOf(ctx, w, pass, log)
	if !ok {
		return factory.EventData{}, false
	}
	missing, changed := r.judgeApprovals(reviews, pr.HeadSHA, names, trust)
	if len(changed) > 0 {
		return r.event(factory.EventChangesRequested, w), true
	}
	if threadsAnswered {
		open, err := r.threadsOpen(ctx, w, trust)
		if err != nil {
			log.Error("check review threads of a waiting work item's PR", "err", err)
			return factory.EventData{}, false
		}
		if open {
			return r.event(factory.EventThreadsOpen, w), true
		}
	}
	if len(missing) == 0 {
		return r.event(factory.EventApproved, w), true
	}
	return factory.EventData{}, false
}
