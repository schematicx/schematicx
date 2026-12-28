package sqlite

import (
	"context"
	"fmt"
)

// CountedVisits is the number of done runs at station on run runID's work item that count toward the station's limit,
// and the visits granted past that limit: those after the latest run that failed with limitReason and was retried
// without a grant.
func (s *Store) CountedVisits(ctx context.Context, runID int64, station, limitReason string) (visits, granted int,
	err error,
) {
	row, err := New(s.reader).CountedVisits(ctx, CountedVisitsParams{
		RunID: runID, Station: station, LimitReason: limitReason,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("count visits to %s for run %d: %w", station, runID, err)
	}
	return int(row.Visits), int(row.Granted), nil
}
