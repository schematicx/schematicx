package run

import (
	"context"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

// closeOutOnEnd sets w's ticket done as completed, and closes its issue's open sub-issues as completed, when w moves to
// End in a factory with a merge station and its PR, stored with run runID, is merged, whether the factory or a person
// merged it and whichever station w ends from. Like the moves, the tracker only mirrors the store, so a failing call
// is logged and swallowed. The branch is kept. Call it outside lockRef.
// Recreates MergeCloseout.closeOut of the old engine at 723c29a5.
func (r *Runner) closeOutOnEnd(ctx context.Context, w workitem.WorkItem, runID int64, next string) {
	issue := github.IssueNumber(w.Ticket)
	closesSubs := r.SubIssues != nil && issue != 0
	closesTicket := r.Tickets != nil && w.Ticket != nil
	if next != End || r.Pulls == nil || !closesSubs && !closesTicket || !r.hasMergeStation(w.Factory) {
		return
	}
	if !r.prMerged(ctx, w, runID) {
		return
	}
	workitem.SetTicketState(ctx, r.Tickets, r.Logger, w, ticket.StateChange{State: ticket.Done, Reason: ticket.Completed})
	if !closesSubs {
		return
	}
	log := r.Logger.With("work_item", w.Ref(), "repo", w.Repo, "issue", issue)
	subs, err := r.SubIssues.ListSubIssues(ctx, w.Repo, issue)
	if err != nil {
		log.Error("list the sub-issues of a merged work item", "err", err)
		return
	}
	for _, sub := range subs {
		if sub.State == "closed" {
			continue
		}
		if err := r.SubIssues.CloseIssue(ctx, sub.Repo, sub.Number, "completed"); err != nil {
			log.Error("close a sub-issue of a merged work item", "sub_issue_repo", sub.Repo, "sub_issue", sub.Number,
				"err", err)
		}
	}
}

// hasMergeStation reports whether factory has a merge station.
func (r *Runner) hasMergeStation(factory string) bool {
	for _, f := range r.Definition.Current().Factories {
		if f.Key == factory {
			_, ok := definition.MergeStation(f)
			return ok
		}
	}
	return false
}

// prMerged reports whether GitHub says the PR stored with run runID is merged; a failure to tell is logged and is no.
func (r *Runner) prMerged(ctx context.Context, w workitem.WorkItem, runID int64) bool {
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
