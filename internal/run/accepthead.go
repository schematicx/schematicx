package run

import (
	"context"
	"errors"
	"fmt"

	"github.com/schematicx/schematicx/internal/workitem"
)

// NotAcceptedError is AcceptHead's answer when the PR's head cannot be accepted as reviewed: Why names the check that
// failed, such as "PR #12's head is still the reviewed head abc123".
type NotAcceptedError struct {
	Why string
}

func (e *NotAcceptedError) Error() string { return e.Why }

// NewerReviewError is MoveReviewedHead's refusal when a review other than the one to move is the latest finished.
type NewerReviewError struct {
	Latest Run
}

func (e *NewerReviewError) Error() string {
	return fmt.Sprintf("%s %d is the latest finished review", e.Latest.Station, e.Latest.Number)
}

// AcceptedHead is what AcceptHead moved: the passing review of PR moved from head Old to head New, both with Tree.
type AcceptedHead struct {
	PR   int
	Old  string
	New  string
	Tree string
}

// AcceptHead moves the work item letter-number's latest passing review from the head it approved to its PR's current
// head, so the merge gate accepts that head, only when GitHub says both heads have the same tree: a rebase or a
// re-made commit with the same content. Any other work item answers a *NotAcceptedError naming the check that failed,
// and an unknown one an error wrapping the store's not found. history, when not nil, is added to the work item's
// history with the move, in one change, its Detail holding the old and new head.
func (r *Runner) AcceptHead(ctx context.Context, letter string, number int, history *workitem.HistoryEntry) (
	AcceptedHead, error,
) {
	ref := workitem.Ref(letter, number)
	w, err := r.Store.WorkItem(ctx, letter, number)
	if err != nil {
		return AcceptedHead{}, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	runs, err := r.Store.Runs(ctx, letter, number)
	if err != nil {
		return AcceptedHead{}, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	pr := 0
	if len(runs) > 0 {
		if pr, _, err = r.Store.PullRequest(ctx, runs[len(runs)-1].ID); err != nil {
			return AcceptedHead{}, fmt.Errorf("accept head of %s: %w", ref, err)
		}
	}
	if pr == 0 {
		return AcceptedHead{}, &NotAcceptedError{Why: "it has no PR"}
	}
	isReview := func(station string) bool {
		_, st, ok := r.findStation(w.Factory, station)
		return ok && st.IsReviewStation()
	}
	review, ok := LatestReview(runs, isReview)
	if !ok {
		return AcceptedHead{}, &NotAcceptedError{Why: "no review of it has finished"}
	}
	reviewed := review.Finish.ReviewedHead
	if reviewed == "" {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("its latest finished review, %s %d, did not pass",
			review.Station, review.Number)}
	}
	if r.Pulls == nil {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("PR #%d cannot be read: no GitHub client", pr)}
	}
	current, err := r.Pulls.PullRequest(ctx, w.Repo, pr)
	if err != nil {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("PR #%d cannot be read from GitHub (%v)", pr, err)}
	}
	head := current.HeadSHA
	if head == reviewed {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("PR #%d's head is still the reviewed head %s", pr,
			reviewed)}
	}
	reviewedTree, err := r.Pulls.CommitTree(ctx, w.Repo, reviewed)
	if err != nil {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("the tree of the reviewed head %s cannot be read "+
			"from GitHub (%v)", reviewed, err)}
	}
	headTree, err := r.Pulls.CommitTree(ctx, w.Repo, head)
	if err != nil {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("the tree of PR #%d's head %s cannot be read from "+
			"GitHub (%v)", pr, head, err)}
	}
	if headTree != reviewedTree {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("PR #%d's head %s has tree %s, not the tree %s of "+
			"the reviewed head %s", pr, head, headTree, reviewedTree, reviewed)}
	}
	history, err = withDetail(history, struct {
		OldHead string `json:"oldHead"`
		NewHead string `json:"newHead"`
	}{OldHead: reviewed, NewHead: head})
	if err != nil {
		return AcceptedHead{}, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	err = r.Store.MoveReviewedHead(ctx, review.ID, reviewed, head, isReview, history)
	if newer := (*NewerReviewError)(nil); errors.As(err, &newer) {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("its latest finished review, %s %d, finished after "+
			"%s %d while accepting", newer.Latest.Station, newer.Latest.Number, review.Station, review.Number)}
	}
	if errors.Is(err, ErrStatusDiffers) {
		return AcceptedHead{}, &NotAcceptedError{Why: fmt.Sprintf("the reviewed head of %s %d changed from %s while "+
			"accepting", review.Station, review.Number, reviewed)}
	}
	if err != nil {
		return AcceptedHead{}, fmt.Errorf("accept head of %s: %w", ref, err)
	}
	return AcceptedHead{PR: pr, Old: reviewed, New: head, Tree: headTree}, nil
}
