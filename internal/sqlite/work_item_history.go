package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// AddWorkItemHistory adds h to the history of the work item letter-number; an unknown work item answers ErrNotFound.
// A nil Detail is stored as an empty object.
func (s *Store) AddWorkItemHistory(ctx context.Context, letter string, number int, h factory.HistoryEntry) error {
	return addHistory(ctx, New(s.writer), letter, number, &h)
}

// addHistory adds h, unless it is nil, to the history of the work item letter-number, in q's transaction.
func addHistory(ctx context.Context, q *Queries, letter string, number int, h *factory.HistoryEntry) error {
	if h == nil {
		return nil
	}
	ref := factory.Ref(letter, number)
	n, err := q.InsertWorkItemHistory(ctx, InsertWorkItemHistoryParams{
		At: formatTime(h.At), ConnectionName: h.Connection, Action: h.Action, Reason: h.Reason,
		Detail: historyDetail(h), Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return fmt.Errorf("add history of %s: %w", ref, err)
	}
	if n == 0 {
		return fmt.Errorf("add history of %s: %w", ref, ErrNotFound)
	}
	return nil
}

// addRunHistory adds h, unless it is nil, to the history of run runID's work item, in q's transaction.
func addRunHistory(ctx context.Context, q *Queries, runID int64, h *factory.HistoryEntry) error {
	if h == nil {
		return nil
	}
	n, err := q.InsertRunWorkItemHistory(ctx, InsertRunWorkItemHistoryParams{
		At: formatTime(h.At), ConnectionName: h.Connection, Action: h.Action, Reason: h.Reason,
		Detail: historyDetail(h), RunID: runID,
	})
	if err != nil {
		return fmt.Errorf("add history of run %d: %w", runID, err)
	}
	if n == 0 {
		return fmt.Errorf("add history of run %d: %w", runID, ErrNotFound)
	}
	return nil
}

func historyDetail(h *factory.HistoryEntry) string {
	if len(h.Detail) == 0 {
		return "{}"
	}
	return string(h.Detail)
}

// WorkItemHistory returns the history of the work item letter-number, oldest first; an unknown work item has none.
func (s *Store) WorkItemHistory(ctx context.Context, letter string, number int) ([]factory.HistoryEntry, error) {
	ref := factory.Ref(letter, number)
	rows, err := New(s.reader).WorkItemHistory(ctx, WorkItemHistoryParams{
		Letter: factory.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return nil, fmt.Errorf("read history of %s: %w", ref, err)
	}
	entries := make([]factory.HistoryEntry, 0, len(rows))
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339, row.At)
		if err != nil {
			return nil, fmt.Errorf("read history of %s: at %q: %w", ref, row.At, err)
		}
		entries = append(entries, factory.HistoryEntry{
			At: at, Connection: row.ConnectionName, Action: row.Action, Reason: row.Reason,
			Detail: json.RawMessage(row.Detail),
		})
	}
	return entries, nil
}
