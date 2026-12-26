package workitem

import (
	"context"
	"log/slog"

	"github.com/schematicx/schematicx/internal/github"
)

// DoneLabel is the label of a work item that has reached the end of its factory.
const DoneLabel = FactoryLabelPrefix + "done"

// endStation is the exit that ends a work item's way through its factory, as the definition names it.
const endStation = "end"

// Labeler adds labels to and removes a label from a GitHub issue; *github.Client is one.
type Labeler interface {
	AddLabels(ctx context.Context, repo string, number int, labels ...string) error
	RemoveLabel(ctx context.Context, repo string, number int, label string) error
}

// StationLabel is the label that shows a work item at station on its issue: factory:<station>, or DoneLabel at end.
func StationLabel(station string) string {
	if station == endStation {
		return DoneLabel
	}
	return FactoryLabelPrefix + station
}

// MoveLabels mirrors w's move from station from ("" at admission) to station to on its issue: it adds to's label, then
// removes from's. Like the Kotlin LabelMirror.move, a failing call is logged and swallowed, since labels only mirror
// the store and the next move adds its label again. A nil labels, or a work item with no issue, does nothing.
func MoveLabels(ctx context.Context, labels Labeler, log *slog.Logger, w WorkItem, from, to string) {
	issue := github.IssueNumber(w.Ticket)
	if labels == nil || issue == 0 {
		return
	}
	added := StationLabel(to)
	if err := labels.AddLabels(ctx, w.Repo, issue, added); err != nil {
		log.Error("add station label", "label", added, "work_item", w.Ref(), "repo", w.Repo, "issue", issue, "err", err)
	}
	removed := StationLabel(from)
	if from == "" || removed == added {
		return
	}
	if err := labels.RemoveLabel(ctx, w.Repo, issue, removed); err != nil {
		log.Error("remove station label", "label", removed, "work_item", w.Ref(), "repo", w.Repo, "issue", issue,
			"err", err)
	}
}

// RemoveTriggerLabel removes trigger, the label that started w at its start station, from w's issue. Like
// MoveLabels, a failing call is logged and swallowed. A nil labels, a work item with no issue, or an empty trigger
// does nothing, and so does a trigger that is also DoneLabel or w's factory label, which the issue keeps at end.
func RemoveTriggerLabel(ctx context.Context, labels Labeler, log *slog.Logger, w WorkItem, trigger string) {
	issue := github.IssueNumber(w.Ticket)
	if labels == nil || issue == 0 || trigger == "" || trigger == DoneLabel || trigger == FactoryLabelPrefix+w.Factory {
		return
	}
	if err := labels.RemoveLabel(ctx, w.Repo, issue, trigger); err != nil {
		log.Error("remove trigger label", "label", trigger, "work_item", w.Ref(), "repo", w.Repo, "issue", issue,
			"err", err)
	}
}
