package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// closeOutOnEnd sets w's ticket done as completed, and its open sub-tasks in its own repo done, as not planned when the
// latest entry w's runs recorded of the sub-task is a skip and else as completed, when w moves to End and its PR, stored with run runID,
// is merged, whether the factory or a person merged it and whichever station w ends from. In a factory without a merge
// station it does so only for a Jira ticket, since a GitHub issue is
// closed by its PR's body. Like the moves, the tracker only mirrors the store, so a failing call is logged; a Jira
// ticket's is kept and sent by the poller, and a sub-task's is dropped. A Jira ticket whose PR is not merged yet
// or cannot be read is left to MirrorPullRequestsOnTickets. The branch is kept. Call it outside lockRef.
// Recreates MergeCloseout.closeOut of the old engine at 723c29a5.
func (r *Engine) closeOutOnEnd(ctx context.Context, w factory.WorkItem, runID int64, next string) {
	if next != factory.End || r.Pulls == nil || r.Tickets == nil || w.Ticket == nil {
		return
	}
	if w.Ticket.JiraKey() == "" && !r.hasMergeStation(w.Factory) {
		return
	}
	if !r.prMerged(ctx, w, runID) {
		return
	}
	r.setTicketDone(ctx, w)
	log := r.Logger.With("work_item", w.Ref(), "ticket", w.Ticket.Key)
	subs, err := r.Tickets.SubTasks(ctx, w.Ticket.Key)
	if err != nil {
		if !errors.Is(err, ticket.ErrUnsupported) {
			log.Error("list the sub-tasks of a merged work item", "err", err)
		}
		return
	}
	entries, err := r.Store.WorkItemEntries(ctx, w.Letter, w.Number, factory.KindSubissue)
	if err != nil {
		log.Error("read the sub-issues recorded for a merged work item", "err", err)
		return
	}
	skipped := subissueKeys(entries, w.Ticket.Key, func(d factory.SubissueData) bool {
		return d.Action == factory.SubissueSkipped
	})
	for _, sub := range subs {
		if sub.State == factory.Done {
			continue
		}
		if !sameRepo(sub.Key, w.Ticket.Key) {
			log.Warn("leave open a sub-task in another repo than its parent's", "sub_task", sub.Key)
			continue
		}
		done := ticket.StateChange{State: factory.Done, Reason: ticket.Completed}
		if skipped[strings.ToLower(sub.Key)] {
			done.Reason = ticket.NotPlanned
		}
		if err := r.Tickets.SetState(ctx, sub.Key, done); err != nil {
			log.Error("close a sub-task of a merged work item", "sub_task", sub.Key, "err", err)
		}
	}
}

// setTicketDone sets w's ticket done as completed. A Jira ticket goes in progress first, since a workflow may offer done
// only from there; when that move cannot be kept, done is not kept either and is left to MirrorPullRequestsOnTickets.
func (r *Engine) setTicketDone(ctx context.Context, w factory.WorkItem) {
	if w.Ticket.JiraKey() != "" {
		if _, err := r.Store.AddTicketStateWrite(ctx, w.Letter, w.Number, factory.InProgress, r.now()); err != nil {
			r.Logger.Error("keep the in progress write of a merged work item's ticket; trying again later",
				"work_item", w.Ref(), "ticket", w.Ticket.Key, "err", err)
			return
		}
	}
	done := ticket.StateChange{State: factory.Done, Reason: ticket.Completed}
	workitem.SetTicketState(ctx, r.Tickets, r.Store, r.Logger, w, done, r.now())
}

// hasMergeStation reports whether factory has a merge station.
func (r *Engine) hasMergeStation(factoryKey string) bool {
	for _, f := range r.Definition.Current().Factories {
		if f.Key == factoryKey {
			_, ok := factory.MergeStation(f)
			return ok
		}
	}
	return false
}

// prMerged reports whether GitHub says the PR stored with run runID is merged; a failure to tell is logged and is no.
func (r *Engine) prMerged(ctx context.Context, w factory.WorkItem, runID int64) bool {
	log := r.Logger.With("work_item", w.Ref(), "repo", w.Repo)
	number, _, err := r.Store.PullRequest(ctx, runID)
	if err != nil {
		log.Error("read the pull request of a work item at end", "err", err)
		return false
	}
	if number == 0 {
		return false
	}
	pr, err := r.Pulls.PullRequest(ctx, w.Repo, number)
	if err != nil {
		log.Error("read whether the pull request of a work item at end is merged", "pr", number, "err", err)
		return false
	}
	return pr.Merged
}
