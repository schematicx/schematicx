-- name: NextWorkItemNumber :one
INSERT INTO letter_counters (letter, last_number) VALUES (?, 1)
ON CONFLICT (letter) DO UPDATE SET last_number = last_number + 1
RETURNING last_number;

-- name: InsertWorkItem :exec
INSERT INTO work_items (
    factory, letter, number, repo, issue_number, title, body, author, issue_created_at, station, created_at, scheduled_by
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: HasWorkItem :one
SELECT EXISTS (SELECT 1 FROM work_items WHERE repo = ? AND issue_number = ?);

-- name: ListWorkItems :many
SELECT * FROM work_items ORDER BY created_at DESC, id DESC;

-- name: LatestScheduledAtEnd :one
SELECT CAST(w.wait_for = '' AND COALESCE((
    SELECT r.status = 'done' AND r.finish_next = 'end' FROM runs r
    WHERE r.work_item_id = w.id AND r.parent_run_id IS NULL ORDER BY r.id DESC LIMIT 1
), 0) AS INTEGER) AS at_end
FROM work_items w
WHERE w.factory = ? AND w.scheduled_by = ? AND w.repo = ?
ORDER BY w.id DESC LIMIT 1;

-- name: LastTick :one
SELECT last_tick FROM scheduled_ticks WHERE factory = ? AND station = ? AND repo = ?;

-- name: SetLastTick :exec
INSERT INTO scheduled_ticks (factory, station, repo, last_tick) VALUES (?, ?, ?, ?)
ON CONFLICT (factory, station, repo) DO UPDATE SET last_tick = excluded.last_tick;
