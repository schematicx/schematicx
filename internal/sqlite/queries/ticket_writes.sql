-- name: AddTicketStateWrite :exec
INSERT OR IGNORE INTO ticket_writes (work_item_id, kind, state, station, created_at)
SELECT w.id, 'state', sqlc.arg(state), sqlc.arg(station), sqlc.arg(created_at) FROM work_items w
WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number) AND NOT EXISTS (
    SELECT 1 FROM ticket_writes l
    WHERE l.id = (SELECT MAX(m.id) FROM ticket_writes m WHERE m.work_item_id = w.id AND m.kind = 'state')
        AND l.state = sqlc.arg(state) AND l.station = sqlc.arg(station));

-- name: JiraWorkItemOfRun :one
SELECT w.letter, w.number
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE r.id = sqlc.arg(run_id) AND t.tracker = sqlc.arg(tracker);

-- name: TicketStateWrite :one
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.station, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link, tw.next_try
FROM ticket_writes tw
JOIN work_items w ON w.id = tw.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number) AND tw.kind = 'state' AND tw.state = sqlc.arg(state)
    AND (tw.state = 'done' OR tw.station = sqlc.arg(station))
ORDER BY tw.id DESC
LIMIT 1;

-- name: PendingTicketWrites :many
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.station, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link, tw.next_try
FROM ticket_writes tw
JOIN work_items w ON w.id = tw.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE tw.status = 'pending' AND t.tracker = sqlc.arg(tracker)
ORDER BY tw.id;

-- name: SetTicketWriteOutcome :execrows
UPDATE ticket_writes SET status = sqlc.arg(status), attempts = attempts + 1, last_error = sqlc.arg(last_error),
    next_try = sqlc.arg(next_try)
WHERE id = sqlc.arg(id);

-- name: AddTicketCommentWrite :exec
INSERT OR IGNORE INTO ticket_writes (work_item_id, kind, text, link, created_at)
SELECT id, 'comment', sqlc.arg(text), sqlc.arg(link), sqlc.arg(created_at) FROM work_items
WHERE letter = sqlc.arg(letter) AND number = sqlc.arg(number);

-- name: TicketCommentWrite :one
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.station, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link, tw.next_try
FROM ticket_writes tw
JOIN work_items w ON w.id = tw.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number) AND tw.kind = 'comment' AND tw.link = sqlc.arg(link);

-- name: MarkTicketWriteSent :execrows
UPDATE ticket_writes SET sent = 1 WHERE id = sqlc.arg(id);

-- name: SetTicketCommentDone :execrows
UPDATE ticket_writes SET status = 'done', attempts = attempts + 1, last_error = '',
    tracker_comment_id = sqlc.arg(tracker_comment_id)
WHERE id = sqlc.arg(id);

-- name: AddTicketPullRequestForRun :exec
INSERT INTO ticket_pull_requests (work_item_id, number, url)
SELECT w.id, sqlc.arg(number), sqlc.arg(url)
FROM runs r
JOIN work_items w ON w.id = r.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE r.id = sqlc.arg(run_id) AND t.tracker = sqlc.arg(tracker)
ON CONFLICT (work_item_id, number) DO UPDATE SET url = excluded.url, next_read = '';

-- name: PullRequestsMissingTicketWrites :many
SELECT letter, number, repo, pr_number, pr_url, needs_comment, needs_done
FROM (
    SELECT w.id, w.letter, w.number, w.repo, p.number AS pr_number, p.url AS pr_url,
        CAST(NOT EXISTS (SELECT 1 FROM ticket_writes c
            WHERE c.work_item_id = w.id AND c.kind = 'comment' AND c.link = p.url) AS INTEGER) AS needs_comment,
        CAST(w.ended = 1 AND p.next_read <= sqlc.arg(now) AND NOT EXISTS (SELECT 1 FROM ticket_writes d
            WHERE d.work_item_id = w.id AND d.kind = 'state' AND d.state = 'done') AS INTEGER) AS needs_done
    FROM ticket_pull_requests p
    JOIN work_items w ON w.id = p.work_item_id
    JOIN tickets t ON t.id = w.ticket_id
    WHERE t.tracker = sqlc.arg(tracker)
) prs
WHERE needs_comment = 1 OR needs_done = 1
ORDER BY id, pr_number;

-- name: SetPullRequestNextRead :execrows
UPDATE ticket_pull_requests SET next_read = sqlc.arg(next_read)
WHERE ticket_pull_requests.number = sqlc.arg(pr_number) AND work_item_id = (SELECT w.id FROM work_items w
    WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number));
