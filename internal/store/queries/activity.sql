-- name: ListActivity :many
-- Spawned runs are left out: they belong to their spawner's agent and tell nothing new about the work item.
SELECT r.id, r.status, r.station, r.finish_next, r.failure_reason, r.ended_at,
    w.factory, w.letter, w.number, w.repo, w.issue_number, w.title
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
WHERE r.parent_run_id IS NULL AND r.ended_at IS NOT NULL
    AND (r.status = 'failed' OR (r.status = 'done' AND r.finish_next <> '' AND r.finish_next <> r.station))
    AND r.ended_at >= sqlc.arg(since)
ORDER BY r.ended_at DESC, r.id DESC
LIMIT sqlc.arg(max_events);
