-- name: TicketCommentPosted :one
SELECT EXISTS (
    SELECT 1 FROM ticket_comments
    WHERE ticket_key = sqlc.arg(ticket_key) AND kind = sqlc.arg(kind) AND markdown_sha256 = sqlc.arg(markdown_sha256)
        AND work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND settled_at IS NULL
) AS posted;

-- name: RecordTicketComment :exec
INSERT OR IGNORE INTO ticket_comments (work_item_id, ticket_key, kind, markdown_sha256, posted_at)
SELECT work_item_id, sqlc.arg(ticket_key), sqlc.arg(kind), sqlc.arg(markdown_sha256), sqlc.arg(posted_at)
FROM runs WHERE runs.id = sqlc.arg(run_id);

-- name: SettleTicketComment :exec
UPDATE ticket_comments SET settled_at = sqlc.arg(settled_at)
WHERE ticket_key = sqlc.arg(ticket_key) AND kind = sqlc.arg(kind) AND markdown_sha256 = sqlc.arg(markdown_sha256)
    AND work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND settled_at IS NULL;
