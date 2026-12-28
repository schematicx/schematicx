package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// AddFactoryEvent stores e, a pause or resume of the whole factory.
func (s *Store) AddFactoryEvent(ctx context.Context, e factory.PauseEvent) error {
	err := New(s.writer).InsertFactoryEvent(ctx, InsertFactoryEventParams{
		At: formatTime(e.At), Kind: string(e.Kind), Connection: e.Connection, Reason: e.Reason,
	})
	if err != nil {
		return fmt.Errorf("add factory event %s: %w", e.Kind, err)
	}
	return nil
}

// FactoryEvents returns the newest limit factory events at or after since, or of all time when since is nil, newest
// first, and whether older ones were cut.
func (s *Store) FactoryEvents(ctx context.Context, since *time.Time, limit int) (events []factory.PauseEvent, more bool,
	err error,
) {
	from := ""
	if since != nil {
		from = formatTime(*since)
	}
	rows, err := New(s.reader).ListFactoryEvents(ctx, ListFactoryEventsParams{Since: from, MaxEvents: int64(limit) + 1})
	if err != nil {
		return nil, false, fmt.Errorf("list factory events: %w", err)
	}
	if len(rows) > limit {
		rows, more = rows[:limit], true
	}
	events = make([]factory.PauseEvent, 0, len(rows))
	for _, row := range rows {
		at, err := time.Parse(time.RFC3339, row.At)
		if err != nil {
			return nil, false, fmt.Errorf("list factory events: time %q of event %d: %w", row.At, row.ID, err)
		}
		events = append(events, factory.PauseEvent{
			At: at, Kind: factory.PauseEventKind(row.Kind), Connection: row.Connection, Reason: row.Reason,
		})
	}
	return events, more, nil
}
