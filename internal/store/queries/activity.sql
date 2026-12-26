-- name: ListActivity :many
-- One row per event, newest first. detail is the move's next station, the failure reason, the question's text or the
-- hold's wait_for, by kind. A spawned run's moves, failures and holds are left out: they go back to its spawner and
-- tell nothing new about the work item. Its questions are told: only the person can answer them. A hold that has
-- cleared leaves no row: Go keeps only a work item's current wait. Neither does a pr_settled hold: it waits for checks,
-- not for a person.
SELECT CAST(CASE r.status WHEN 'failed' THEN 'fail' ELSE 'moved' END AS TEXT) AS kind,
    CAST(r.ended_at AS TEXT) AS at, r.id AS event_id, r.station AS station,
    CAST(CASE r.status WHEN 'failed' THEN r.failure_reason ELSE r.finish_next END AS TEXT) AS detail,
    CAST(0 AS INTEGER) AS pr_number,
    w.factory, w.letter, w.number, w.repo, w.title,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = w.ticket_id), '') AS TEXT) AS ticket
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
WHERE r.parent_run_id IS NULL AND r.ended_at IS NOT NULL
    AND (r.status = 'failed' OR (r.status = 'done' AND r.finish_next <> '' AND r.finish_next <> r.station))
    AND r.ended_at >= sqlc.arg(since)
UNION ALL
SELECT 'merged', s.merged_at, s.rowid, '', '', s.number,
    w.factory, w.letter, w.number, w.repo, w.title,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = w.ticket_id), '') AS TEXT) AS ticket
FROM pull_request_sizes s
JOIN work_items w ON w.id = (SELECT MIN(m.id) FROM work_items m WHERE m.repo = s.repo AND m.pr_number = s.number)
WHERE s.merged_at >= sqlc.arg(since)
UNION ALL
SELECT 'question', e.created_at, e.id, r.station, COALESCE(json_extract(e.data, '$.text'), ''), 0,
    w.factory, w.letter, w.number, w.repo, w.title,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = w.ticket_id), '') AS TEXT) AS ticket
FROM run_entries e
JOIN runs r ON r.id = e.run_id
JOIN work_items w ON w.id = r.work_item_id
WHERE e.kind = 'question' AND e.created_at >= sqlc.arg(since)
UNION ALL
SELECT 'hold', r.ended_at, r.id, w.station, w.wait_for, 0,
    w.factory, w.letter, w.number, w.repo, w.title,
    CAST(COALESCE((SELECT json_object('tracker', t.tracker, 'key', t.key, 'tracker_id', t.tracker_id, 'url', t.url,
    'title', t.title, 'text', t.text, 'author', t.author, 'created_at', t.created_at, 'state', t.state)
    FROM tickets t WHERE t.id = w.ticket_id), '') AS TEXT) AS ticket
FROM work_items w
JOIN runs r ON r.id = w.wait_run_id
WHERE w.wait_for NOT IN ('', 'pr_settled') AND r.parent_run_id IS NULL AND r.ended_at IS NOT NULL AND r.ended_at >= sqlc.arg(since)
ORDER BY at DESC, event_id DESC, kind
LIMIT sqlc.arg(max_events);
