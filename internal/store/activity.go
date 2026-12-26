package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Activity returns the newest limit events at or after since, or of all time when since is nil, newest first, and
// whether older ones were cut. A failed run is a Fail event and a done run that handed the work item to another station
// a Moved one, each at the run's end. A pull request with a measured merge is one Merged event at its merge, told on
// the first work item that has it. An agent's question, a spawned agent's too, is a Need event at its asking, and a
// work item held at a wait station a Need event at the end of the run that finished there. Spawned runs give no
// other event.
func (s *Store) Activity(ctx context.Context, since *time.Time, limit int) (events []activity.Event, more bool,
	err error,
) {
	from := ""
	if since != nil {
		from = formatTime(*since)
	}
	rows, err := New(s.reader).ListActivity(ctx, ListActivityParams{
		Since: sql.NullString{String: from, Valid: true}, MaxEvents: int64(limit) + 1,
	})
	if err != nil {
		return nil, false, fmt.Errorf("list activity: %w", err)
	}
	if len(rows) > limit {
		rows, more = rows[:limit], true
	}
	events = make([]activity.Event, 0, len(rows))
	for _, row := range rows {
		e, err := activityEvent(row)
		if err != nil {
			return nil, false, fmt.Errorf("list activity: %w", err)
		}
		events = append(events, e)
	}
	return events, more, nil
}

func activityEvent(row ListActivityRow) (activity.Event, error) {
	at, err := time.Parse(time.RFC3339, row.At)
	if err != nil {
		return activity.Event{}, fmt.Errorf("time %q of %s event %d: %w", row.At, row.Kind, row.EventID, err)
	}
	t, err := toTicket(row.Ticket)
	if err != nil {
		return activity.Event{}, fmt.Errorf("%s event %d: %w", row.Kind, row.EventID, err)
	}
	e := activity.Event{
		At: at, Station: row.Station,
		Item: workitem.WorkItem{
			Factory: row.Factory, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo,
			Ticket: t, Title: row.Title,
		},
	}
	switch row.Kind {
	case "moved":
		e.Kind, e.To = activity.Moved, row.Detail
	case "fail":
		e.Kind, e.Reason = activity.Fail, row.Detail
	case "merged":
		e.Kind, e.PR = activity.Merged, int(row.PrNumber)
	case "question":
		e.Kind, e.Question = activity.Need, row.Detail
	case "hold":
		e.Kind, e.WaitFor = activity.Need, row.Detail
	default:
		return activity.Event{}, fmt.Errorf("unknown event kind %q", row.Kind)
	}
	return e, nil
}
