package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/usage"
)

// PullRequestUsage returns the stored sizes of the pull requests of repos, matched case-insensitively, merged within
// span, by merge time, repo and number. Each carries the work item with that repo and pull request and the highest
// id, and per station the token sums of all that work item's runs, whatever their status, retries and spawned agents
// included.
func (s *Store) PullRequestUsage(ctx context.Context, repos []string, span usage.Range) ([]usage.PullRequestUsage,
	error,
) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("read usage: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := New(tx)
	rows, err := q.UsagePullRequests(ctx, UsagePullRequestsParams{
		From: rangeBound(span.From), To: rangeBound(span.To), Repos: repos,
	})
	if err != nil {
		return nil, fmt.Errorf("read usage of pull requests: %w", err)
	}
	prs := make([]usage.PullRequestUsage, 0, len(rows))
	byWorkItem := map[int64][]int{}
	var workItemIDs []int64
	for _, row := range rows {
		mergedAt, err := time.Parse(time.RFC3339, row.MergedAt)
		if err != nil {
			return nil, fmt.Errorf("read merged_at %q of %s#%d: %w", row.MergedAt, row.Repo, row.Number, err)
		}
		pr := usage.PullRequestUsage{
			Size: usage.PullRequestSize{
				Repo: row.Repo, Number: int(row.Number), MergeCommit: row.MergeCommit, Title: row.Title,
				MergedAt: mergedAt, ChangedLines: int(row.ChangedLines),
			},
			Tokens: map[string]usage.Tokens{},
		}
		if row.WorkItemID.Valid {
			pr.WorkItem = &usage.WorkItemRef{
				Factory: row.Factory.String, Letter: row.Letter.String, Number: int(row.WorkItemNumber.Int64),
			}
			id := row.WorkItemID.Int64
			if _, listed := byWorkItem[id]; !listed {
				workItemIDs = append(workItemIDs, id)
			}
			byWorkItem[id] = append(byWorkItem[id], len(prs))
		}
		prs = append(prs, pr)
	}
	if len(workItemIDs) == 0 {
		return prs, nil
	}
	tokens, err := q.UsageStationTokens(ctx, workItemIDs)
	if err != nil {
		return nil, fmt.Errorf("read usage of stations: %w", err)
	}
	for _, t := range tokens {
		for _, i := range byWorkItem[t.WorkItemID] {
			prs[i].Tokens[t.Station] = usage.Tokens{
				Input: t.InputTokens, CacheCreation: t.CacheCreationTokens, CacheRead: t.CacheReadTokens,
				Output: t.OutputTokens,
			}
		}
	}
	return prs, nil
}

// rangeBound is end as merged_at is stored, nil for an open end. merged_at holds whole seconds, so end is rounded up to
// one: a merge at whole second m is at or after end, and before end, exactly as it is against that second.
func rangeBound(end *time.Time) any {
	if end == nil {
		return nil
	}
	t := *end
	if rounded := t.Truncate(time.Second); !rounded.Equal(t) {
		t = rounded.Add(time.Second)
	}
	return formatTime(t)
}
