package workitem

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/ticket"
)

// TicketCommenter comments on tickets of a tracker that lets nobody choose a comment's id, and finds its own comments
// again; jira.Tracker is one.
type TicketCommenter interface {
	// PostComment posts markdown as a comment on the ticket with key and answers the comment's id.
	PostComment(ctx context.Context, key, markdown string) (string, error)
	// OwnComment answers the id of a comment on the ticket with key by the tracker's own account that links to link,
	// "" when there is none.
	OwnComment(ctx context.Context, key, link string) (string, error)
}

// CommentOnTicket keeps a comment of markdown about link, such as a PR's URL, for w's Jira ticket in writes and tries
// it at once through comments, unless RetryTicketWrites is sending writes's writes right now; one not tried or that
// fails stays pending for it. A work item gets one comment per
// link: a later call about the same link does nothing. A nil comments or writes, or a work item whose ticket is not
// Jira's, does nothing; at is when the write is made.
func CommentOnTicket(ctx context.Context, comments TicketCommenter, writes TicketWrites, log *slog.Logger,
	w factory.WorkItem, link, markdown string, at time.Time,
) {
	if comments == nil || writes == nil || w.Ticket.JiraKey() == "" {
		return
	}
	unlock, locked := trySending(writes)
	defer unlock()
	kept, err := writes.AddTicketCommentWrite(ctx, w.Letter, w.Number, link, markdown, at)
	if err != nil {
		log.Error("keep a comment on a work item's ticket; it is not posted", "work_item", w.Ref(),
			"ticket", w.Ticket.Key, "link", link, "err", err)
		return
	}
	if kept.Status != factory.WritePending || !locked {
		return
	}
	tryComment(ctx, comments, writes, log, kept)
}

// tryComment sends the comment w and keeps its outcome, reporting whether it is no longer pending. A comment marked
// sent may have reached the tracker without its answer, so it is looked for on the ticket first and posted again only
// when it is not there; it is marked sent before every POST.
func tryComment(ctx context.Context, comments TicketCommenter, writes TicketWrites, log *slog.Logger,
	w factory.TicketWrite,
) bool {
	log = log.With("work_item", factory.Ref(w.Letter, w.Number), "ticket", w.Ticket, "link", w.Link)
	if w.Sent {
		id, err := comments.OwnComment(ctx, w.Ticket, w.Link)
		if err != nil {
			return keepCommentFailure(ctx, writes, log, w, err)
		}
		if id != "" {
			return keepCommentDone(ctx, writes, log, w, id)
		}
	}
	if err := writes.MarkTicketWriteSent(ctx, w.ID); err != nil {
		log.Error("mark a comment on a work item's ticket sent; trying it again at a later poll", "err", err)
		return false
	}
	id, err := comments.PostComment(ctx, w.Ticket, w.Text)
	if err != nil {
		return keepCommentFailure(ctx, writes, log, w, err)
	}
	return keepCommentDone(ctx, writes, log, w, id)
}

func keepCommentDone(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.TicketWrite, id string) bool {
	if err := writes.SetTicketCommentDone(ctx, w.ID, id); err != nil {
		log.Error("keep a comment on a work item's ticket done", "comment", id, "err", err)
		return false
	}
	return true
}

func keepCommentFailure(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.TicketWrite,
	err error,
) bool {
	status := factory.WritePending
	if errors.Is(err, ticket.ErrUnsupported) {
		status = factory.WriteGivenUp
	} else {
		log.Error("comment on a work item's ticket; trying again at a later poll", "err", err)
	}
	if err := writes.SetTicketWriteOutcome(ctx, w.ID, status, err.Error()); err != nil {
		log.Error("keep the outcome of a comment on a work item's ticket", "err", err)
	}
	return status != factory.WritePending
}
