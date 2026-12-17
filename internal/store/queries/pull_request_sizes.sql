-- name: InsertPullRequestSize :exec
INSERT INTO pull_request_sizes (repo, number, merge_commit, title, merged_at, changed_lines)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (repo, number) DO NOTHING;

-- name: PullRequestSize :one
SELECT repo, number, merge_commit, title, merged_at, changed_lines
FROM pull_request_sizes
WHERE repo = ? AND number = ?;
