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

// CommentOnTicket keeps a comment of markdown about link, such as a PR's URL, for w's Jira ticket in writes, for
// RetryTicketWrites to post. A work item gets one comment per link: a later call about the same link does nothing. A nil
// writes, or a work item whose ticket is not Jira's, does nothing; at is when the write is made.
func CommentOnTicket(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.WorkItem, link,
	markdown string, at time.Time,
) {
	if writes == nil || w.Ticket.JiraKey() == "" {
		return
	}
	if _, err := writes.AddTicketCommentWrite(ctx, w.Letter, w.Number, link, markdown, at); err != nil {
		log.Error("keep a comment on a work item's ticket; it is not posted", "work_item", w.Ref(),
			"ticket", w.Ticket.Key, "link", link, "err", err)
	}
}

// tryComment sends the comment w and keeps its outcome. A comment marked sent may have reached the tracker without its
// answer, so it is looked for on the ticket first and posted again only when it is not there; it is marked sent before
// every POST.
func tryComment(ctx context.Context, comments TicketCommenter, writes TicketWrites, log *slog.Logger,
	w factory.TicketWrite, now func() time.Time,
) {
	log = log.With("work_item", factory.Ref(w.Letter, w.Number), "ticket", w.Ticket, "link", w.Link)
	if w.Sent {
		id, err := comments.OwnComment(ctx, w.Ticket, w.Link)
		if err != nil {
			keepCommentFailure(ctx, writes, log, w, err, now)
			return
		}
		if id != "" {
			keepCommentDone(ctx, writes, log, w, id)
			return
		}
	}
	if err := writes.MarkTicketWriteSent(ctx, w.ID); err != nil {
		log.Error("mark a comment on a work item's ticket sent; trying it again at a later poll", "err", err)
		return
	}
	id, err := comments.PostComment(ctx, w.Ticket, w.Text)
	if err != nil {
		keepCommentFailure(ctx, writes, log, w, err, now)
		return
	}
	keepCommentDone(ctx, writes, log, w, id)
}

func keepCommentDone(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.TicketWrite, id string) {
	if err := writes.SetTicketCommentDone(ctx, w.ID, id); err != nil {
		log.Error("keep a comment on a work item's ticket done", "comment", id, "err", err)
	}
}

func keepCommentFailure(ctx context.Context, writes TicketWrites, log *slog.Logger, w factory.TicketWrite,
	err error, now func() time.Time,
) {
	status := factory.WritePending
	if errors.Is(err, ticket.ErrUnsupported) {
		status = factory.WriteGivenUp
	} else {
		log.Error("comment on a work item's ticket; trying again later", "err", err)
	}
	if err := writes.SetTicketWriteOutcome(ctx, w.ID, status, err.Error(), nextTry(w.Attempts, now())); err != nil {
		log.Error("keep the outcome of a comment on a work item's ticket", "err", err)
	}
}
