package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// WorkItemDetail is a work item with its change count, its latest run with that run's entries when it has one, and
// its agents.
type WorkItemDetail struct {
	Item    workitem.WorkItem
	Seq     int64
	Run     *run.Run
	Entries []run.Entry
	// Agents holds the latest run of each agent, one per visit to a station, in the order the agents first started.
	Agents []run.Run
	// PR is the work item's pull request, nil until one is recorded.
	PR *PullRequest
	// WaitFor is what the work item is held at its station for, "" when it is not held.
	WaitFor string
	// WaitingOnSpawns is how many spawns of Run it has not collected while it waits on them, else 0.
	WaitingOnSpawns int
	// AskingStation and AskingNumber are the station and agent number of a spawned run that waits for the person's reply
	// and has none yet, "" and 0 when none does.
	AskingStation string
	AskingNumber  int
	// ReviewAsking is how the reviewer of the work item's hold was asked again, nil when it is not held or was not asked.
	ReviewAsking *run.ReviewAsking
}

// PullRequest is the number and URL of a work item's pull request, and whether its size was recorded at its merge,
// with its title and added and deleted lines as GitHub last gave them: "" and nil until known.
type PullRequest struct {
	Number    int
	URL       string
	Merged    bool
	Title     string
	Additions *int
	Deletions *int
}

func workItemPullRequest(row WorkItem, merged bool) *PullRequest {
	if !row.PrNumber.Valid {
		return nil
	}
	return &PullRequest{
		Number: int(row.PrNumber.Int64), URL: row.PrUrl.String, Merged: merged, Title: row.PrTitle.String,
		Additions: nullInt(row.PrAdditions), Deletions: nullInt(row.PrDeletions),
	}
}

func nullInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

// WorkItemDetail returns the work item letter-number read in one snapshot, or ErrNotFound when there is none.
func (s *Store) WorkItemDetail(ctx context.Context, letter string, number int) (WorkItemDetail, error) {
	ref := workitem.Ref(letter, number)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	row, err := q.GetWorkItemByRef(ctx, GetWorkItemByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	w, err := toWorkItem(row)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail := WorkItemDetail{Item: w, Seq: row.Seq, WaitFor: row.WaitFor}
	if row.PrNumber.Valid {
		merged, err := q.IsPullRequestMerged(ctx, IsPullRequestMergedParams{Repo: row.Repo, Number: row.PrNumber.Int64})
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: merged: %w", ref, err)
		}
		detail.PR = workItemPullRequest(row, merged)
	}
	if row.WaitFor != "" && row.WaitRunID.Valid {
		askings, err := reviewAskings(ctx, q, []int64{row.WaitRunID.Int64})
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
		if asking, ok := askings[row.WaitRunID.Int64]; ok {
			detail.ReviewAsking = &asking
		}
	}
	agentRows, err := q.ListAgentRuns(ctx, row.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: agents: %w", ref, err)
	}
	detail.Agents = make([]run.Run, 0, len(agentRows))
	for _, ar := range agentRows {
		r, err := toRun(ar)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
		}
		detail.Agents = append(detail.Agents, r)
	}
	asking, err := q.AskingSpawnOfWorkItem(ctx, row.ID)
	switch {
	case err == nil:
		detail.AskingStation, detail.AskingNumber = asking.Station, int(asking.AgentNumber)
	case !errors.Is(err, sql.ErrNoRows):
		return WorkItemDetail{}, fmt.Errorf("read work item %s: asking spawn: %w", ref, err)
	}
	runRow, err := q.LatestRunOfWorkItem(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, nil
	}
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: latest run: %w", ref, err)
	}
	r, err := toRun(runRow)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	detail.Run = &r
	detail.Entries, err = runEntries(ctx, q, runRow.ID)
	if err != nil {
		return WorkItemDetail{}, fmt.Errorf("read work item %s: %w", ref, err)
	}
	if r.Status == run.Waiting && r.WaitsOnSpawns {
		n, err := q.CountUncollectedSpawns(ctx, runRow.ID)
		if err != nil {
			return WorkItemDetail{}, fmt.Errorf("read work item %s: spawns: %w", ref, err)
		}
		detail.WaitingOnSpawns = int(n)
	}
	return detail, nil
}

// AgentRun is one agent's latest run with that run's entries.
type AgentRun struct {
	Run     run.Run
	Entries []run.Entry
}

// AgentRun returns the latest run of agent agentNumber at station of the work item letter-number, with its entries,
// read in one snapshot. An unknown work item or agent answers ErrNotFound.
func (s *Store) AgentRun(ctx context.Context, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		var a AgentRun
		a, err = agentRun(ctx, New(tx), letter, number, station, agentNumber)
		if err == nil {
			return a, nil
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return AgentRun{}, fmt.Errorf("read agent %s %d of %s: %w", station, agentNumber, workitem.Ref(letter, number), err)
}

func agentRun(ctx context.Context, q *Queries, letter string, number int, station string, agentNumber int) (AgentRun,
	error,
) {
	workItemID, err := q.WorkItemIDByRef(ctx, WorkItemIDByRefParams{
		Letter: workitem.NormalLetter(letter), Number: int64(number),
	})
	if err != nil {
		return AgentRun{}, err
	}
	row, err := q.LatestRunOfAgent(ctx, LatestRunOfAgentParams{
		WorkItemID: workItemID, Station: station, AgentNumber: int64(agentNumber),
	})
	if err != nil {
		return AgentRun{}, err
	}
	r, err := toRun(row)
	if err != nil {
		return AgentRun{}, err
	}
	entries, err := runEntries(ctx, q, row.ID)
	if err != nil {
		return AgentRun{}, err
	}
	return AgentRun{Run: r, Entries: entries}, nil
}
