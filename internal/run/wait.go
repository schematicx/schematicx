package run

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/workitem"
)

// CheckWaits looks once at every work item held at its station and settles each whose wait is over: it stores and
// publishes the event entry, then moves the work item to the exit its agent chose, with its issue's station label.
// A wait that is not over, a PR closed without merging, or a GitHub call that fails leaves the work item waiting for
// the next pass, logged. Waits live only in the store, so a restarted server picks them up on its first pass. Its
// error is only a failing store.
func (r *Runner) CheckWaits(ctx context.Context) error {
	waits, err := r.Store.ListGitHubWaits(ctx)
	if err != nil {
		return fmt.Errorf("check waits: %w", err)
	}
	for _, w := range waits {
		if err := ctx.Err(); err != nil {
			return err
		}
		event, over := r.waitOver(ctx, w)
		if !over {
			continue
		}
		if err := r.settle(ctx, w, event); err != nil {
			return fmt.Errorf("check waits: %w", err)
		}
	}
	return nil
}

// waitOver reports whether what w waits for has happened, with the event entry's data saying what did. A merged PR
// ends a person_approval wait too, as merging by hand is the strongest approval.
func (r *Runner) waitOver(ctx context.Context, w Wait) (EventData, bool) {
	log := r.Logger.With("work_item", w.Item.Ref(), "waits_for", w.WaitFor, "pr", w.PR)
	if w.WaitFor != WaitPRMerged && w.WaitFor != WaitPersonApproval {
		log.Error("cannot check the wait: unknown waits_for value")
		return EventData{}, false
	}
	if w.PR == 0 {
		log.Warn("the work item has no PR; it keeps waiting")
		return EventData{}, false
	}
	if r.Pulls == nil {
		log.Error("cannot check the wait: no GitHub client is set up")
		return EventData{}, false
	}
	pr, err := r.Pulls.PullRequest(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read PR of a waiting work item", "err", err)
		return EventData{}, false
	}
	if pr.Merged {
		return EventData{Event: EventMerged, PR: w.PR, At: formatTime(r.now())}, true
	}
	if pr.State == "closed" {
		log.Warn("PR closed without merging; the work item keeps waiting")
		return EventData{}, false
	}
	if w.WaitFor == WaitPRMerged {
		return EventData{}, false
	}
	reviews, err := r.Pulls.Reviews(ctx, w.Item.Repo, w.PR)
	if err != nil {
		log.Error("read reviews of a waiting work item's PR", "err", err)
		return EventData{}, false
	}
	tokenLogin := ""
	if r.Trust != nil {
		tokenLogin = r.Trust.TokenLogin()
	}
	if !approvalFrom(reviews, pr.HeadSHA, r.trusted, tokenLogin) {
		return EventData{}, false
	}
	return EventData{Event: EventApproved, PR: w.PR, At: formatTime(r.now())}, true
}

// approvalFrom reports whether reviews approve the PR at headSHA: among the latest APPROVED or CHANGES_REQUESTED
// review of each trusted login other than tokenLogin, none requests changes and one approves headSHA. A COMMENTED
// review does not replace an earlier verdict. Recreates approvalFrom of the old engine at 723c29a5.
func approvalFrom(reviews []github.Review, headSHA string, trusted func(login string) bool, tokenLogin string) bool {
	latest := map[string]github.Review{}
	for _, rv := range reviews {
		if rv.State != reviewApproved && rv.State != reviewChangesRequested {
			continue
		}
		if !trusted(rv.Author) || (tokenLogin != "" && strings.EqualFold(rv.Author, tokenLogin)) {
			continue
		}
		latest[strings.ToLower(rv.Author)] = rv
	}
	approved := false
	for _, rv := range latest {
		if rv.State == reviewChangesRequested {
			return false
		}
		if rv.CommitID == headSHA {
			approved = true
		}
	}
	return approved
}

const (
	reviewApproved         = "APPROVED"
	reviewChangesRequested = "CHANGES_REQUESTED"
)

// settle ends w's wait with an event entry holding data and moves its work item on, publishing the entry, then the
// move, followed by the waiting status when the exit is a wait station, or the done status when the exit is End.
func (r *Runner) settle(ctx context.Context, w Wait, data EventData) error {
	at := r.now()
	entry, err := NewEntry(KindEvent, data, at)
	if err != nil {
		return fmt.Errorf("settle wait of %s: %w", w.Item.Ref(), err)
	}
	if err := r.settleLocked(ctx, w, entry, at); err != nil {
		return err
	}
	// Outside lockRef: GitHub may be slow, and a failed label call must not hold up or fail the move.
	workitem.MoveLabels(ctx, r.Labels, r.Logger, w.Item, w.Item.Station, w.Next)
	r.Wake()
	return nil
}

func (r *Runner) settleLocked(ctx context.Context, w Wait, entry Entry, at time.Time) error {
	ref := w.Item.Ref()
	unlock := r.lockRef(ref)
	defer unlock()
	eventSeq, endSeq, moved, err := r.Store.SettleWait(ctx, w.RunID, entry, r.waitStation(w.Item.Factory, w.Next), at)
	if err != nil {
		return fmt.Errorf("settle wait of %s: %w", ref, err)
	}
	entry.Seq = eventSeq
	r.Events.Publish(Event{WorkItem: ref, Seq: eventSeq, Entry: &entry})
	r.publishMove(ref, endSeq, moved)
	return nil
}
