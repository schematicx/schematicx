-- name: AddTicketStateWrite :exec
INSERT OR IGNORE INTO ticket_writes (work_item_id, kind, state, created_at)
SELECT id, 'state', sqlc.arg(state), sqlc.arg(created_at) FROM work_items
WHERE letter = sqlc.arg(letter) AND number = sqlc.arg(number);

-- name: TicketStateWrite :one
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link
FROM ticket_writes tw
JOIN work_items w ON w.id = tw.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE w.letter = sqlc.arg(letter) AND w.number = sqlc.arg(number) AND tw.kind = 'state' AND tw.state = sqlc.arg(state);

-- name: PendingTicketWrites :many
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link
FROM ticket_writes tw
JOIN work_items w ON w.id = tw.work_item_id
JOIN tickets t ON t.id = w.ticket_id
WHERE tw.status = 'pending' AND t.tracker = sqlc.arg(tracker)
ORDER BY tw.id;

-- name: SetTicketWriteOutcome :execrows
UPDATE ticket_writes SET status = sqlc.arg(status), attempts = attempts + 1, last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id);

-- name: AddTicketCommentWrite :exec
INSERT OR IGNORE INTO ticket_writes (work_item_id, kind, text, link, created_at)
SELECT id, 'comment', sqlc.arg(text), sqlc.arg(link), sqlc.arg(created_at) FROM work_items
WHERE letter = sqlc.arg(letter) AND number = sqlc.arg(number);

-- name: TicketCommentWrite :one
SELECT tw.id, w.letter, w.number, t.tracker, t.key AS ticket_key, tw.kind, tw.state, tw.text, tw.created_at, tw.status,
    tw.attempts, tw.last_error, tw.sent, tw.tracker_comment_id, tw.link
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

-- name: PullRequestsMissingTicketWrites :many
SELECT letter, number, repo, pr_number, pr_url, needs_comment, needs_done
FROM (
    SELECT w.id, w.letter, w.number, w.repo, CAST(w.pr_number AS INTEGER) AS pr_number, CAST(w.pr_url AS TEXT) AS pr_url,
        CAST(NOT EXISTS (SELECT 1 FROM ticket_writes c
            WHERE c.work_item_id = w.id AND c.kind = 'comment' AND c.link = w.pr_url) AS INTEGER) AS needs_comment,
        CAST(w.pr_next_read <= sqlc.arg(now) AND NOT EXISTS (SELECT 1 FROM ticket_writes d
            WHERE d.work_item_id = w.id AND d.kind = 'state' AND d.state = 'done') AS INTEGER) AS needs_done
    FROM work_items w
    JOIN tickets t ON t.id = w.ticket_id
    WHERE t.tracker = sqlc.arg(tracker) AND w.pr_number > 0 AND w.pr_url != ''
) prs
WHERE needs_comment = 1 OR needs_done = 1
ORDER BY id;

-- name: SetPullRequestNextRead :execrows
UPDATE work_items SET pr_next_read = sqlc.arg(next_read)
WHERE letter = sqlc.arg(letter) AND number = sqlc.arg(number) AND pr_number = sqlc.arg(pr_number);
