package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// AddTicketStateWrite keeps a pending write of state, for the ticket's status at station, to the ticket of the work item
// letter-number, made at at, and returns the kept write, whatever its status. A done write is kept once per work item;
// another is not kept when the work item's latest state write is of the same state and station.
func (s *Store) AddTicketStateWrite(ctx context.Context, letter string, number int, state factory.State,
	station string, at time.Time,
) (factory.TicketWrite, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return factory.TicketWrite{}, fmt.Errorf("keep the %s write of %s: %w", state, factory.Ref(letter, number), err)
	}
	q := New(tx)
	err = q.AddTicketStateWrite(ctx, AddTicketStateWriteParams{
		State: string(state), Station: station, CreatedAt: at.UTC().Format(time.RFC3339), Letter: letter,
		Number: int64(number),
	})
	var row TicketStateWriteRow
	if err == nil {
		row, err = q.TicketStateWrite(ctx, TicketStateWriteParams{
			Letter: letter, Number: int64(number), State: string(state), Station: station,
		})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		_ = tx.Rollback()
		return factory.TicketWrite{}, fmt.Errorf("keep the %s write of %s: %w", state, factory.Ref(letter, number), err)
	}
	return ticketWrite(PendingTicketWritesRow(row))
}

// keepJiraArrival keeps the in progress write for station of the Jira ticket of run runID's work item, in the
// transaction of the move there, so that no stop between the two loses it; a work item without one keeps none.
func keepJiraArrival(ctx context.Context, q *Queries, runID int64, station string, at time.Time) error {
	w, err := q.JiraWorkItemOfRun(ctx, JiraWorkItemOfRunParams{RunID: runID, Tracker: factory.JiraTracker})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		err = q.AddTicketStateWrite(ctx, AddTicketStateWriteParams{
			State: string(factory.InProgress), Station: station, CreatedAt: formatTime(at), Letter: w.Letter,
			Number: w.Number,
		})
	}
	if err != nil {
		return fmt.Errorf("keep the ticket's write: %w", err)
	}
	return nil
}

// AddTicketCommentWrite keeps a pending comment of text, about link, on the ticket of the work item letter-number,
// made at at, unless one about link is kept already, and returns the kept write, whatever its status.
func (s *Store) AddTicketCommentWrite(ctx context.Context, letter string, number int, link, text string,
	at time.Time,
) (factory.TicketWrite, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return factory.TicketWrite{}, fmt.Errorf("keep the comment on %s about %s: %w", factory.Ref(letter, number),
			link, err)
	}
	q := New(tx)
	err = q.AddTicketCommentWrite(ctx, AddTicketCommentWriteParams{
		Text: text, Link: link, CreatedAt: at.UTC().Format(time.RFC3339), Letter: letter, Number: int64(number),
	})
	var row TicketCommentWriteRow
	if err == nil {
		row, err = q.TicketCommentWrite(ctx, TicketCommentWriteParams{Letter: letter, Number: int64(number), Link: link})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		_ = tx.Rollback()
		return factory.TicketWrite{}, fmt.Errorf("keep the comment on %s about %s: %w", factory.Ref(letter, number),
			link, err)
	}
	return ticketWrite(PendingTicketWritesRow(row))
}

// MarkTicketWriteSent keeps that the comment write with id is about to be sent, so that a later try, also after a
// restart, looks for it on the ticket before it sends it again.
func (s *Store) MarkTicketWriteSent(ctx context.Context, id int64) error {
	n, err := New(s.writer).MarkTicketWriteSent(ctx, id)
	if err == nil && n == 0 {
		err = fmt.Errorf("no such write")
	}
	if err != nil {
		return fmt.Errorf("mark ticket write %d sent: %w", id, err)
	}
	return nil
}

// SetTicketCommentDone counts one more try of the comment write with id and keeps it done as the tracker's comment
// commentID.
func (s *Store) SetTicketCommentDone(ctx context.Context, id int64, commentID string) error {
	n, err := New(s.writer).SetTicketCommentDone(ctx, SetTicketCommentDoneParams{TrackerCommentID: commentID, ID: id})
	if err == nil && n == 0 {
		err = fmt.Errorf("no such write")
	}
	if err != nil {
		return fmt.Errorf("keep ticket write %d done as comment %s: %w", id, commentID, err)
	}
	return nil
}

// PendingTicketWrites returns the pending writes to tickets of tracker, oldest first.
func (s *Store) PendingTicketWrites(ctx context.Context, tracker string) ([]factory.TicketWrite, error) {
	rows, err := New(s.reader).PendingTicketWrites(ctx, tracker)
	if err != nil {
		return nil, fmt.Errorf("list the pending writes to %s tickets: %w", tracker, err)
	}
	writes := make([]factory.TicketWrite, 0, len(rows))
	for _, row := range rows {
		w, err := ticketWrite(row)
		if err != nil {
			return nil, err
		}
		writes = append(writes, w)
	}
	return writes, nil
}

// SetTicketWriteOutcome counts one more try of the write with id and keeps status and lastError, "" for none, as its
// outcome, and nextTry as when a pending one is tried again.
func (s *Store) SetTicketWriteOutcome(ctx context.Context, id int64, status factory.TicketWriteStatus,
	lastError string, nextTry time.Time,
) error {
	n, err := New(s.writer).SetTicketWriteOutcome(ctx, SetTicketWriteOutcomeParams{
		Status: string(status), LastError: lastError, NextTry: nextTry.UTC().Format(time.RFC3339), ID: id,
	})
	if err == nil && n == 0 {
		err = fmt.Errorf("no such write")
	}
	if err != nil {
		return fmt.Errorf("keep the outcome of ticket write %d: %w", id, err)
	}
	return nil
}

// PullRequestsMissingTicketWrites returns every PR work items from tracker's tickets ever had that lacks a write to the ticket:
// the comment with the PR's link, or, when the work item has ended and the PR's next read is due at now, the move to done,
// oldest work item first.
func (s *Store) PullRequestsMissingTicketWrites(ctx context.Context, tracker string, now time.Time) (
	[]factory.TicketPullRequest, error,
) {
	rows, err := New(s.reader).PullRequestsMissingTicketWrites(ctx, PullRequestsMissingTicketWritesParams{
		Now: now.UTC().Format(time.RFC3339), Tracker: tracker,
	})
	if err != nil {
		return nil, fmt.Errorf("list the pull requests missing from %s tickets: %w", tracker, err)
	}
	prs := make([]factory.TicketPullRequest, 0, len(rows))
	for _, row := range rows {
		prs = append(prs, factory.TicketPullRequest{
			Letter: row.Letter, Number: int(row.Number), Repo: row.Repo, PR: int(row.PrNumber), URL: row.PrUrl,
			NeedsComment: row.NeedsComment != 0, NeedsDone: row.NeedsDone != 0,
		})
	}
	return prs, nil
}

// SetPullRequestNextRead keeps that PR pr of the work item letter-number is read again at next, so that
// PullRequestsMissingTicketWrites does not answer it as needing done before; SetPullRequest makes it due at once.
func (s *Store) SetPullRequestNextRead(ctx context.Context, letter string, number, pr int, next time.Time) error {
	_, err := New(s.writer).SetPullRequestNextRead(ctx, SetPullRequestNextReadParams{
		NextRead: next.UTC().Format(time.RFC3339), Letter: letter, Number: int64(number), PrNumber: int64(pr),
	})
	if err != nil {
		return fmt.Errorf("keep the next read of PR #%d of %s: %w", pr, factory.Ref(letter, number), err)
	}
	return nil
}

func ticketWrite(row PendingTicketWritesRow) (factory.TicketWrite, error) {
	created, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return factory.TicketWrite{}, fmt.Errorf("read ticket write %d: %w", row.ID, err)
	}
	var nextTry time.Time
	if row.NextTry != "" {
		if nextTry, err = time.Parse(time.RFC3339, row.NextTry); err != nil {
			return factory.TicketWrite{}, fmt.Errorf("read ticket write %d: %w", row.ID, err)
		}
	}
	return factory.TicketWrite{
		ID: row.ID, Letter: row.Letter, Number: int(row.Number), Tracker: row.Tracker, Ticket: row.TicketKey,
		Kind: factory.TicketWriteKind(row.Kind), State: factory.State(row.State), Station: row.Station, Text: row.Text, CreatedAt: created,
		Status: factory.TicketWriteStatus(row.Status), Attempts: int(row.Attempts), LastError: row.LastError,
		Sent: row.Sent != 0, TrackerCommentID: row.TrackerCommentID, Link: row.Link,
		NextTry: nextTry,
	}, nil
}
