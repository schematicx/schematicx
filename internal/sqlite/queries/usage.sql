-- The range comes before the repos: sqlc numbers it ?1 and ?2, which a slice expanded ahead of it would shift.
-- name: UsagePullRequests :many
SELECT s.repo, s.number, s.merge_commit, s.title, s.merged_at, s.changed_lines,
    w.id AS work_item_id, w.factory, w.letter, w.number AS work_item_number
FROM pull_request_sizes s
LEFT JOIN work_items w ON w.id = (
    SELECT max(x.id) FROM work_items x WHERE x.repo = s.repo AND x.pr_number = s.number
)
WHERE (sqlc.narg('from') IS NULL OR s.merged_at >= sqlc.narg('from'))
    AND (sqlc.narg('to') IS NULL OR s.merged_at < sqlc.narg('to'))
    AND s.repo IN (sqlc.slice('repos'))
ORDER BY s.merged_at, s.repo, s.number;

-- name: UsageStationTokens :many
SELECT work_item_id, station,
    CAST(sum(input_tokens) AS INTEGER) AS input_tokens,
    CAST(sum(cache_creation_tokens) AS INTEGER) AS cache_creation_tokens,
    CAST(sum(cache_read_tokens) AS INTEGER) AS cache_read_tokens,
    CAST(sum(output_tokens) AS INTEGER) AS output_tokens
FROM runs
WHERE work_item_id IN (sqlc.slice('work_item_ids'))
GROUP BY work_item_id, station
ORDER BY work_item_id, station;
