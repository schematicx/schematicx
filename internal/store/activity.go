package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/activity"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Activity returns the newest limit events ended at or after since, or of all time when since is nil, newest first,
// and whether older ones were cut. A failed run is a Fail event and a done run that handed the work item to another
// station a Moved one, each at the run's end; spawned runs give none.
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
		at, err := time.Parse(time.RFC3339, row.EndedAt.String)
		if err != nil {
			return nil, false, fmt.Errorf("list activity: ended_at %q of run %d: %w", row.EndedAt.String, row.ID, err)
		}
		e := activity.Event{
			At: at, Kind: activity.Moved, Station: row.Station, To: row.FinishNext,
			Item: workitem.WorkItem{
				Factory: row.Factory, Letter: row.Letter, Number: int(row.Number), Repo: row.Repo,
				Issue: int(row.IssueNumber), Title: row.Title,
			},
		}
		if run.Status(row.Status) == run.Failed {
			e.Kind, e.To, e.Reason = activity.Fail, "", row.FailureReason
		}
		events = append(events, e)
	}
	return events, more, nil
}
