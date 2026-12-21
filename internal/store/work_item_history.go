package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/workitem"
)

// AddWorkItemHistory adds h to the history of the work item letter-number; an unknown work item answers ErrNotFound.
// A nil Detail is stored as an empty object.
func (s *Store) AddWorkItemHistory(ctx context.Context, letter string, number int, h workitem.HistoryEntry) error {
	ref := workitem.Ref(letter, number)
	detail := "{}"
	if len(h.Detail) > 0 {
		detail = string(h.Detail)
	}
	n, err := New(s.writer).InsertWorkItemHistory(ctx, InsertWorkItemHistoryParams{
		At: formatTime(h.At), ConnectionName: h.Connection, Action: h.Action, Reason: h.Reason, Detail: detail,
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return fmt.Errorf("add history of %s: %w", ref, err)
	}
	if n == 0 {
		return fmt.Errorf("add history of %s: %w", ref, ErrNotFound)
	}
	return nil
}

// WorkItemHistory returns the history of the work item letter-number, oldest first; an unknown work item has none.
func (s *Store) WorkItemHistory(ctx context.Context, letter string, number int) ([]workitem.HistoryEntry, error) {
	ref := workitem.Ref(letter, number)
	rows, err := New(s.reader).WorkItemHistory(ctx, WorkItemHistoryParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return nil, fmt.Errorf("read history of %s: %w", ref, err)
	}
	entries := make([]workitem.HistoryEntry, 0, len(rows))
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339, row.At)
		if err != nil {
			return nil, fmt.Errorf("read history of %s: at %q: %w", ref, row.At, err)
		}
		entries = append(entries, workitem.HistoryEntry{
			At: at, Connection: row.ConnectionName, Action: row.Action, Reason: row.Reason,
			Detail: json.RawMessage(row.Detail),
		})
	}
	return entries, nil
}
