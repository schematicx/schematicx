package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/usage"
)

// RecordPullRequestSize stores size unless its repo's pull request of that number already has one, which is kept.
func (s *Store) RecordPullRequestSize(ctx context.Context, size usage.PullRequestSize) error {
	err := New(s.writer).InsertPullRequestSize(ctx, InsertPullRequestSizeParams{
		Repo: size.Repo, Number: int64(size.Number), MergeCommit: size.MergeCommit, Title: size.Title,
		MergedAt: formatTime(size.MergedAt), ChangedLines: int64(size.ChangedLines),
	})
	if err != nil {
		return fmt.Errorf("record size of %s#%d: %w", size.Repo, size.Number, err)
	}
	return nil
}

// PullRequestSize returns the stored size of repo's pull request number; one with none answers ErrNotFound.
func (s *Store) PullRequestSize(ctx context.Context, repo string, number int) (usage.PullRequestSize, error) {
	row, err := New(s.reader).PullRequestSize(ctx, PullRequestSizeParams{Repo: repo, Number: int64(number)})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return usage.PullRequestSize{}, fmt.Errorf("read size of %s#%d: %w", repo, number, err)
	}
	mergedAt, err := time.Parse(time.RFC3339, row.MergedAt)
	if err != nil {
		return usage.PullRequestSize{}, fmt.Errorf("read merged_at %q of %s#%d: %w", row.MergedAt, repo, number, err)
	}
	return usage.PullRequestSize{
		Repo: row.Repo, Number: int(row.Number), MergeCommit: row.MergeCommit, Title: row.Title, MergedAt: mergedAt,
		ChangedLines: int(row.ChangedLines),
	}, nil
}

// UnmeasuredPullRequests returns the numbers of the work items' pull requests in repos, matched case-insensitively,
// that have no stored size, by repo as the work items spell it.
func (s *Store) UnmeasuredPullRequests(ctx context.Context, repos []string) (map[string][]int, error) {
	rows, err := New(s.reader).UnmeasuredPullRequests(ctx, repos)
	if err != nil {
		return nil, fmt.Errorf("list unmeasured pull requests: %w", err)
	}
	numbers := map[string][]int{}
	for _, row := range rows {
		numbers[row.Repo] = append(numbers[row.Repo], int(row.PrNumber.Int64))
	}
	return numbers, nil
}
