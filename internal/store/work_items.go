package store

import (
	"context"
	"errors"
	"fmt"
	"time"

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

func toWorkItem(row WorkItem) (workitem.WorkItem, error) {
	issueCreated, err := time.Parse(time.RFC3339, row.IssueCreatedAt)
	if err != nil {
		return workitem.WorkItem{}, fmt.Errorf("work item %d issue_created_at %q: %w", row.ID, row.IssueCreatedAt, err)
	}
	created, err := time.Parse(time.RFC3339, row.CreatedAt)
	if err != nil {
		return workitem.WorkItem{}, fmt.Errorf("work item %d created_at %q: %w", row.ID, row.CreatedAt, err)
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
	}, nil
}
