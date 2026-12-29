package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/schematicx/schematicx/internal/factory"
)

// WorkItemRun is a work item with its latest run, when it has one.
type WorkItemRun struct {
	Item factory.WorkItem
	Run  *factory.Run
	// WaitFor is what the work item is held at its station for, "" when it is not held; WaitPR is its PR, 0 for none.
	WaitFor string
	WaitPR  int
	// WaitServer is the MCP server an mcp_sign_in hold waits for a sign-in to, "" for any other.
	WaitServer string
	// PR is the work item's pull request, nil when it has none.
	PR *PullRequest
	// Replied is whether Run waits with a reply of the person the engine has not resumed it on yet.
	Replied bool
	// AskingStation is the station of a spawned run that waits for the person's reply and has none yet, "" when none does.
	AskingStation string
	// SpawnStations holds the station of each spawn of Run's agent that has not ended, in start order; nil for none.
	SpawnStations []string
	// ReviewAsking is how the reviewer of the work item's hold was asked again, nil when it is not held or was not asked.
	ReviewAsking *factory.ReviewAsking
}

// ListWorkItemsWithRuns returns every work item with its latest run, newest admission first.
func (s *Store) ListWorkItemsWithRuns(ctx context.Context) ([]WorkItemRun, error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	rows, err := q.ListWorkItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	runRows, err := q.ListLatestRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	mergedIDs, err := q.ListMergedWorkItemIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	merged := make(map[int64]bool, len(mergedIDs))
	for _, id := range mergedIDs {
		merged[id] = true
	}
	askingRows, err := q.ListAskingSpawnStations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	asking := make(map[int64]string, len(askingRows))
	for _, row := range askingRows {
		asking[row.WorkItemID] = row.Station
	}
	spawnRows, err := q.ListUnendedSpawnStations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	spawns := make(map[int64][]string)
	for _, row := range spawnRows {
		spawns[row.WorkItemID] = append(spawns[row.WorkItemID], row.Station)
	}
	var holds []int64
	for _, got := range rows {
		if row := got.WorkItem; row.WaitFor != "" && row.WaitRunID.Valid {
			holds = append(holds, row.WaitRunID.Int64)
		}
	}
	askings, err := reviewAskings(ctx, q, holds)
	if err != nil {
		return nil, fmt.Errorf("list work items with runs: %w", err)
	}
	latest := make(map[int64]*factory.Run, len(runRows))
	replied := make(map[int64]bool, len(runRows))
	for _, row := range runRows {
		replied[row.WorkItemID] = row.Status == string(factory.RunWaiting) && row.RepliedAt.Valid
		r, err := toRun(row)
		if err != nil {
			return nil, fmt.Errorf("list work items with runs: %w", err)
		}
		latest[row.WorkItemID] = &r
	}
	items := make([]WorkItemRun, 0, len(rows))
	for _, got := range rows {
		row := got.WorkItem
		w, err := toWorkItem(row, got.Ticket)
		if err != nil {
			return nil, fmt.Errorf("list work items with runs: %w", err)
		}
		item := WorkItemRun{
			Item: w, Run: latest[row.ID], WaitFor: row.WaitFor, WaitPR: int(row.PrNumber.Int64), AskingStation: asking[row.ID],
			Replied: replied[row.ID], SpawnStations: spawns[row.ID], WaitServer: row.WaitServer,
		}
		if item.PR, err = workItemPullRequest(row, merged[row.ID]); err != nil {
			return nil, fmt.Errorf("list work items with runs: %s: %w", w.Ref(), err)
		}
		if asking, ok := askings[row.WaitRunID.Int64]; ok && row.WaitFor != "" && row.WaitRunID.Valid {
			item.ReviewAsking = &asking
		}
		items = append(items, item)
	}
	return items, nil
}
