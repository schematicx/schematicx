-- name: InsertPullRequestSize :exec
INSERT INTO pull_request_sizes (repo, number, merge_commit, title, merged_at, changed_lines)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (repo, number) DO NOTHING;

-- name: PullRequestSize :one
SELECT repo, number, merge_commit, title, merged_at, changed_lines
FROM pull_request_sizes
WHERE repo = ? AND number = ?;

-- name: UnmeasuredPullRequests :many
SELECT DISTINCT w.repo, w.pr_number
FROM work_items w
WHERE w.pr_number IS NOT NULL AND w.pr_number > 0 AND w.repo IN (sqlc.slice('repos'))
    AND NOT EXISTS (SELECT 1 FROM pull_request_sizes s WHERE s.repo = w.repo AND s.number = w.pr_number)
ORDER BY w.repo, w.pr_number;

-- name: ListMergedWorkItemIDs :many
SELECT w.id
FROM work_items w
JOIN pull_request_sizes s ON s.repo = w.repo AND s.number = w.pr_number;

-- name: IsPullRequestMerged :one
SELECT EXISTS (SELECT 1 FROM pull_request_sizes WHERE repo = ? AND number = ?);

-- name: LatestRunOfPullRequest :one
SELECT r.id, w.letter, w.number
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
WHERE w.repo = sqlc.arg(repo) AND w.pr_number = sqlc.arg(pr_number) AND r.parent_run_id IS NULL
ORDER BY r.id DESC
LIMIT 1;
