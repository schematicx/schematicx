package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// InsertWorkItem stores w under the next number of its letter and returns that number. The counter and the row
// change in one transaction, and a reference is never handed out twice, even after its row is gone or its letter
// moves to another factory. w.Number is ignored.
func (s *Store) InsertWorkItem(ctx context.Context, w workitem.WorkItem) (int, error) {
	if w.Letter == "" {
		return 0, fmt.Errorf("insert work item %s#%d: no letter", w.Repo, w.Issue)
	}
	letter := workitem.NormalLetter(w.Letter)
	var originFactory, originStation string
	if w.Origin != nil {
		originFactory, originStation = w.Origin.Factory, w.Origin.Station
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("insert work item %s#%d: %w", w.Repo, w.Issue, err)
	}
	q := New(tx)
	number, err := q.NextWorkItemNumber(ctx, letter)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("insert work item %s#%d: next number: %w", w.Repo, w.Issue, err), tx.Rollback())
	}
	err = q.InsertWorkItem(ctx, InsertWorkItemParams{
		Factory:        w.Factory,
		Letter:         letter,
		Number:         number,
		Repo:           w.Repo,
		IssueNumber:    int64(w.Issue),
		Title:          w.Title,
		Body:           w.Body,
		Author:         w.Author,
		IssueCreatedAt: w.IssueCreatedAt.UTC().Format(time.RFC3339),
		Station:        w.Station,
		CreatedAt:      w.CreatedAt.UTC().Format(time.RFC3339),
		ScheduledBy:    sql.NullString{String: w.ScheduledBy, Valid: w.ScheduledBy != ""},
		OriginFactory:  sql.NullString{String: originFactory, Valid: w.Origin != nil},
		OriginStation:  sql.NullString{String: originStation, Valid: w.Origin != nil},
		StartStation:   sql.NullString{String: w.StartStation, Valid: w.StartStation != ""},
	})
	if err != nil {
		return 0, errors.Join(fmt.Errorf("insert work item %s#%d: %w", w.Repo, w.Issue, err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("insert work item %s#%d: commit: %w", w.Repo, w.Issue, err)
	}
	return int(number), nil
}

// HasWorkItem reports whether a work item exists for issue in repo (owner/repo).
func (s *Store) HasWorkItem(ctx context.Context, repo string, issue int) (bool, error) {
	exists, err := New(s.reader).HasWorkItem(ctx, HasWorkItemParams{Repo: repo, IssueNumber: int64(issue)})
	if err != nil {
		return false, fmt.Errorf("find work item %s#%d: %w", repo, issue, err)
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
func (s *Store) SetIssueText(ctx context.Context, letter string, number int, text run.IssueText,
	history *workitem.HistoryEntry,
) error {
	ref := workitem.Ref(letter, number)
	letter = workitem.NormalLetter(letter)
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
func (s *Store) ListWorkItems(ctx context.Context) ([]workitem.WorkItem, error) {
	rows, err := New(s.reader).ListWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items: %w", err)
	}
	items := make([]workitem.WorkItem, 0, len(rows))
	for _, row := range rows {
		w, err := toWorkItem(row)
		if err != nil {
			return nil, fmt.Errorf("list work items: %w", err)
		}
		items = append(items, w)
	}
	return items, nil
}

// WorkItem returns the work item letter-number, or ErrNotFound when there is none.
func (s *Store) WorkItem(ctx context.Context, letter string, number int) (workitem.WorkItem, error) {
	row, err := New(s.reader).GetWorkItemByRef(ctx, GetWorkItemByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return workitem.WorkItem{}, fmt.Errorf("read work item %s: %w", workitem.Ref(letter, number), err)
	}
	return toWorkItem(row)
}

func toWorkItem(row WorkItem) (workitem.WorkItem, error) {
	issueCreated, err := time.Parse(time.RFC3339, row.IssueCreatedAt)
	if err != nil {
		return workitem.WorkItem{}, fmt.Errorf("work item %d issue_created_at %q: %w", row.ID, row.IssueCreatedAt, err)
	}
	created, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return workitem.WorkItem{}, fmt.Errorf("work item %d created_at %q: %w", row.ID, row.CreatedAt, err)
	}
	var origin *workitem.Origin
	if row.OriginFactory.Valid && row.OriginStation.Valid {
		origin = &workitem.Origin{Factory: row.OriginFactory.String, Station: row.OriginStation.String}
	}
	return workitem.WorkItem{
		Factory:        row.Factory,
		Letter:         row.Letter,
		Number:         int(row.Number),
		Repo:           row.Repo,
		Issue:          int(row.IssueNumber),
		Title:          row.Title,
		Body:           row.Body,
		Author:         row.Author,
		IssueCreatedAt: issueCreated,
		Station:        row.Station,
		CreatedAt:      created,
		ScheduledBy:    row.ScheduledBy.String,
		Origin:         origin,
		StartStation:   row.StartStation.String,
		Ended:          row.Ended != 0,
	}, nil
}
