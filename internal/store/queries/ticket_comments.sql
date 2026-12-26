-- name: TicketCommentPosted :one
SELECT EXISTS (
    SELECT 1 FROM ticket_comments
    WHERE ticket_key = sqlc.arg(ticket_key) AND kind = sqlc.arg(kind)
        AND work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id))
) AS posted;

-- name: RecordTicketComment :exec
INSERT OR IGNORE INTO ticket_comments (work_item_id, ticket_key, kind, posted_at)
SELECT work_item_id, sqlc.arg(ticket_key), sqlc.arg(kind), sqlc.arg(posted_at) FROM runs WHERE runs.id = sqlc.arg(run_id);
