-- name: NextWorkItemNumber :one
INSERT INTO letter_counters (letter, last_number) VALUES (?, 1)
ON CONFLICT (letter) DO UPDATE SET last_number = last_number + 1
RETURNING last_number;

-- name: InsertTicket :one
INSERT INTO tickets (tracker, key, tracker_id, url, title, text, author, created_at, state)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: InsertWorkItem :exec
INSERT INTO work_items (
    factory, letter, number, repo, ticket_id, title, body, station, created_at, scheduled_by, origin_factory,
    origin_station, start_station
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: HasWorkItem :one
SELECT EXISTS (
    SELECT 1 FROM work_items w JOIN tickets t ON t.id = w.ticket_id
    WHERE t.tracker = sqlc.arg(tracker)
        AND (t.key = sqlc.arg(key) OR (t.tracker_id <> '' AND t.tracker_id = sqlc.arg(tracker_id)))
);

-- name: ListWorkItems :many
SELECT sqlc.embed(work_items), CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = work_items.ticket_id), '') AS TEXT) AS ticket
FROM work_items ORDER BY created_at DESC, id DESC;

-- name: LatestScheduledAtEnd :one
SELECT w.ended AS at_end
FROM work_items w
WHERE w.factory = ? AND w.scheduled_by = ? AND w.repo = ?
ORDER BY w.id DESC LIMIT 1;

-- name: LastTick :one
SELECT last_tick FROM scheduled_ticks WHERE factory = ? AND station = ? AND repo = ?;

-- name: SetLastTick :exec
INSERT INTO scheduled_ticks (factory, station, repo, last_tick) VALUES (?, ?, ?, ?)
ON CONFLICT (factory, station, repo) DO UPDATE SET last_tick = excluded.last_tick;

-- name: SetWorkItemIssueText :exec
UPDATE work_items SET title = ?, body = ? WHERE letter = ? AND number = ?;

-- name: SetWorkItemRepo :execrows
-- A spawned run's checkout is of the repo the work item had at its spawn, so a repo once set stays while one is not
-- ended or has a branch of its own.
UPDATE work_items SET repo = ? WHERE letter = ? AND number = ? AND branch_made = 0 AND pr_number IS NULL
    AND (repo = '' OR NOT EXISTS (
        SELECT 1 FROM runs s WHERE s.work_item_id = work_items.id AND s.parent_run_id IS NOT NULL
            AND (s.status NOT IN ('done', 'failed') OR s.spawn_branch <> '')));
