package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// InsertWorkItem stores w, and its ticket when it has one, under the next number of its letter and returns that
// number. The counter and the rows change in one transaction, and a reference is never handed out twice, even after
// its row is gone or its letter moves to another factory. A second work item for the same tracker and ticket key
// fails. w.Number is ignored. A Jira ticket in progress gets its pending state write in the same transaction, so that a
// stop right after it loses no move.
func (s *Store) InsertWorkItem(ctx context.Context, w factory.WorkItem) (int, error) {
	what := "insert work item in " + w.Repo
	if w.Ticket != nil {
		what = fmt.Sprintf("insert work item for %s %s", w.Ticket.Tracker, w.Ticket.Key)
	}
	if w.Letter == "" {
		return 0, fmt.Errorf("%s: no letter", what)
	}
	letter := factory.NormalLetter(w.Letter)
	var originFactory, originStation string
	if w.Origin != nil {
		originFactory, originStation = w.Origin.Factory, w.Origin.Station
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	q := New(tx)
	number, err := q.NextWorkItemNumber(ctx, letter)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("%s: next number: %w", what, err), tx.Rollback())
	}
	var ticketID sql.NullInt64
	if t := w.Ticket; t != nil {
		ticketID.Int64, err = q.InsertTicket(ctx, InsertTicketParams{
			Tracker: t.Tracker, Key: t.Key, TrackerID: t.TrackerID, Url: t.URL, Title: t.Title, Text: t.Text,
			Author: t.Author, CreatedAt: formatTime(t.CreatedAt), State: string(t.State),
		})
		if err != nil {
			return 0, errors.Join(fmt.Errorf("%s: ticket: %w", what, err), tx.Rollback())
		}
		ticketID.Valid = true
	}
	err = q.InsertWorkItem(ctx, InsertWorkItemParams{
		Factory:       w.Factory,
		Letter:        letter,
		Number:        number,
		Repo:          w.Repo,
		TicketID:      ticketID,
		Title:         w.Title,
		Body:          w.Body,
		Station:       w.Station,
		CreatedAt:     formatTime(w.CreatedAt),
		ScheduledBy:   sql.NullString{String: w.ScheduledBy, Valid: w.ScheduledBy != ""},
		OriginFactory: sql.NullString{String: originFactory, Valid: w.Origin != nil},
		OriginStation: sql.NullString{String: originStation, Valid: w.Origin != nil},
		StartStation:  sql.NullString{String: w.StartStation, Valid: w.StartStation != ""},
	})
	if err != nil {
		return 0, errors.Join(fmt.Errorf("%s: %w", what, err), tx.Rollback())
	}
	if w.Ticket.JiraKey() != "" && w.Ticket.State == factory.InProgress {
		err = q.AddTicketStateWrite(ctx, AddTicketStateWriteParams{
			State: string(factory.InProgress), Station: w.Station, CreatedAt: formatTime(w.CreatedAt), Letter: letter,
			Number: number,
		})
		if err != nil {
			return 0, errors.Join(fmt.Errorf("%s: keep its in progress write: %w", what, err), tx.Rollback())
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("%s: commit: %w", what, err)
	}
	return int(number), nil
}

// HasWorkItem reports whether a work item exists for the ticket in tracker with key or, when trackerID is not empty,
// with trackerID, so a ticket the tracker gave a new key stays one work item.
func (s *Store) HasWorkItem(ctx context.Context, tracker, key, trackerID string) (bool, error) {
	exists, err := New(s.reader).HasWorkItem(ctx, HasWorkItemParams{Tracker: tracker, Key: key, TrackerID: trackerID})
	if err != nil {
		return false, fmt.Errorf("find work item for %s %s: %w", tracker, key, err)
	}
	return exists, nil
}

// HasOpenScheduled reports whether the latest work item station scheduled on repo in factory has not reached end:
// it is open while its run is running, queued, waiting or failed, and ends once its latest main-line run finished
// done to end and nothing holds it.
func (s *Store) HasOpenScheduled(ctx context.Context, factory, station, repo string) (bool, error) {
	atEnd, err := New(s.reader).LatestScheduledAtEnd(ctx, LatestScheduledAtEndParams{
		Factory:     factory,
		ScheduledBy: sql.NullString{String: station, Valid: true},
		Repo:        repo,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find open item %s scheduled on %s in %s: %w", station, repo, factory, err)
	}
	return atEnd == 0, nil
}

// LastTick returns when station's schedule last ticked for repo in factory, and false when it never has.
func (s *Store) LastTick(ctx context.Context, factory, station, repo string) (time.Time, bool, error) {
	text, err := New(s.reader).LastTick(ctx, LastTickParams{Factory: factory, Station: station, Repo: repo})
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read last tick of %s on %s in %s: %w", station, repo, factory, err)
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("last tick of %s on %s in %s %q: %w", station, repo, factory, text, err)
	}
	return at, true, nil
}

// SetLastTick records at as when station's schedule last ticked for repo in factory.
func (s *Store) SetLastTick(ctx context.Context, factory, station, repo string, at time.Time) error {
	err := New(s.writer).SetLastTick(ctx, SetLastTickParams{
		Factory:  factory,
		Station:  station,
		Repo:     repo,
		LastTick: at.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("set last tick of %s on %s in %s: %w", station, repo, factory, err)
	}
	return nil
}

// SetIssueText stores text as the work item letter-number's issue title and body, for its next run; a queued run is
// marked as starting from updated issue text. history, when not nil, is added to the work item's history in the same
// transaction. An unknown work item answers ErrNotFound.
func (s *Store) SetIssueText(ctx context.Context, letter string, number int, text factory.IssueText,
	history *factory.HistoryEntry,
) error {
	ref := factory.Ref(letter, number)
	letter = factory.NormalLetter(letter)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set issue text of %s: %w", ref, err)
	}
	_, err = New(tx).WorkItemIDByRef(ctx, WorkItemIDByRefParams{Letter: letter, Number: int64(number)})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err == nil {
		err = updateIssueText(ctx, New(tx), letter, number, text.Title, text.Body)
	}
	if err == nil {
		err = addHistory(ctx, New(tx), letter, number, history)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("set issue text of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("set issue text of %s: commit: %w", ref, err)
	}
	return nil
}

// SetWorkItemRepo stores repo as the work item letter-number's repo and adds history, when not nil, to its history in
// the same change, and reports whether it did: once its branch is made or a pull request is stored, the repo stays, and
// a repo it has stays while a spawned run of it is not ended or has a branch. An unknown work item answers ErrNotFound.
func (s *Store) SetWorkItemRepo(ctx context.Context, letter string, number int, repo string,
	history *factory.HistoryEntry,
) (bool, error) {
	ref := factory.Ref(letter, number)
	letter = factory.NormalLetter(letter)
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("set repo of %s: %w", ref, err)
	}
	q := New(tx)
	n, err := q.SetWorkItemRepo(ctx, SetWorkItemRepoParams{Repo: repo, Letter: letter, Number: int64(number)})
	if err == nil && n == 0 {
		_, err = q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{Letter: letter, Number: int64(number)})
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
	}
	if err == nil && n > 0 {
		err = addHistory(ctx, q, letter, number, history)
	}
	if err != nil {
		return false, errors.Join(fmt.Errorf("set repo of %s: %w", ref, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("set repo of %s: commit: %w", ref, err)
	}
	return n > 0, nil
}

func updateIssueText(ctx context.Context, q *Queries, letter string, number int, title, body string) error {
	err := q.SetWorkItemIssueText(ctx, SetWorkItemIssueTextParams{
		Title: title, Body: body, Letter: letter, Number: int64(number),
	})
	if err != nil {
		return fmt.Errorf("set text: %w", err)
	}
	if _, err := q.MarkQueuedRunIssueUpdated(ctx, MarkQueuedRunIssueUpdatedParams{
		Letter: letter, Number: int64(number),
	}); err != nil {
		return fmt.Errorf("mark queued run: %w", err)
	}
	return nil
}

// ListWorkItems returns every work item, newest admission first.
func (s *Store) ListWorkItems(ctx context.Context) ([]factory.WorkItem, error) {
	rows, err := New(s.reader).ListWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items: %w", err)
	}
	items := make([]factory.WorkItem, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row.WorkItem, row.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list work items: %w", err)
		}
		items = append(items, w)
	}
	return items, nil
}

// WorkItem returns the work item letter-number, or ErrNotFound when there is none.
func (s *Store) WorkItem(ctx context.Context, letter string, number int) (factory.WorkItem, error) {
	row, err := New(s.reader).GetWorkItemByRef(ctx, GetWorkItemByRefParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return factory.WorkItem{}, fmt.Errorf("read work item %s: %w", factory.Ref(letter, number), err)
	}
	return toWorkItem(row.WorkItem, row.Ticket)
}

// toWorkItem is row with the ticket queries give as ticketJSON, a JSON object of the tickets row, "" for none.
func toWorkItem(row WorkItem, ticketJSON string) (factory.WorkItem, error) {
	t, err := toTicket(ticketJSON)
	if err != nil {
		return factory.WorkItem{}, fmt.Errorf("work item %d: %w", row.ID, err)
	}
	created, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return factory.WorkItem{}, fmt.Errorf("work item %d created_at %q: %w", row.ID, row.CreatedAt, err)
	}
	var origin *factory.Origin
	if row.OriginFactory.Valid && row.OriginStation.Valid {
		origin = &factory.Origin{Factory: row.OriginFactory.String, Station: row.OriginStation.String}
	}
	return factory.WorkItem{
		Factory:      row.Factory,
		Letter:       row.Letter,
		Number:       int(row.Number),
		Repo:         row.Repo,
		Ticket:       t,
		Title:        row.Title,
		Body:         row.Body,
		Station:      row.Station,
		CreatedAt:    created,
		ScheduledBy:  row.ScheduledBy.String,
		Origin:       origin,
		StartStation: row.StartStation.String,
		Ended:        row.Ended != 0,
	}, nil
}

type ticketWire struct {
	Tracker   string `json:"tracker"`
	Key       string `json:"key"`
	TrackerID string `json:"tracker_id"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	State     string `json:"state"`
}

// toTicket decodes the JSON object of a tickets row the queries select as ticket, nil for "".
func toTicket(ticketJSON string) (*factory.Ticket, error) {
	if ticketJSON == "" {
		return nil, nil
	}
	var wire ticketWire
	if err := json.Unmarshal([]byte(ticketJSON), &wire); err != nil {
		return nil, fmt.Errorf("ticket %q: %w", ticketJSON, err)
	}
	created, err := time.Parse(time.RFC3339, wire.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("ticket %s created_at %q: %w", wire.Key, wire.CreatedAt, err)
	}
	return &factory.Ticket{
		Tracker: wire.Tracker, Key: wire.Key, TrackerID: wire.TrackerID, URL: wire.URL, Title: wire.Title,
		Text: wire.Text, Author: wire.Author, CreatedAt: created, State: factory.State(wire.State),
	}, nil
}
