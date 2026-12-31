package sqlite

import (
	"strings"
	"testing"
)

// queryPlan is the details of SQLite's plan for query with args, joined by "; ".
func queryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.reader.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("scan: %v", err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return strings.Join(plan, "; ")
}

func TestWaitingToolsEntryQueries_SearchOnlyTheEntriesWithAWaitingCallThroughTheirIndex(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		query string
		args  []any
	}{
		{name: "LatestWaitingToolsEntriesHolding", query: latestWaitingToolsEntriesHolding, args: []any{1, `"id":"t1"`}},
		{name: "WaitingToolsEntries", query: waitingToolsEntries, args: []any{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a migrated database
			s := openMigrated(t)

			// When SQLite plans the query
			plan := queryPlan(t, s, tc.query, tc.args...)

			// Then it searches the index of the tools entries with a waiting call, not every entry of the run
			if !strings.Contains(plan, "INDEX run_entries_waiting") {
				t.Errorf("plan = %q, want a search of run_entries_waiting", plan)
			}
		})
	}
}
