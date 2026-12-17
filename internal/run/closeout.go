package run

import (
	"context"

	"github.com/schematicx/schematicx/internal/workitem"
)

// closeOutOnEnd closes w's issue and its open sub-issues as completed when w moves from its factory's merge station to
// End, whether the factory or a person merged its PR. Like the station labels, GitHub only mirrors the store, so a
// failing call is logged and swallowed. The branch is kept. Call it outside lockRef.
// Recreates MergeCloseout.closeOut of the old engine at 723c29a5.
func (r *Runner) closeOutOnEnd(ctx context.Context, w workitem.WorkItem, next string) {
	if next != End || r.SubIssues == nil || w.Issue == 0 || !r.isMergeStation(w.Factory, w.Station) {
		return
	}
	log := r.Logger.With("work_item", w.Ref(), "repo", w.Repo, "issue", w.Issue)
	if err := r.SubIssues.CloseIssue(ctx, w.Repo, w.Issue, "completed"); err != nil {
		log.Error("close the issue of a merged work item", "err", err)
	}
	subs, err := r.SubIssues.ListSubIssues(ctx, w.Repo, w.Issue)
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
