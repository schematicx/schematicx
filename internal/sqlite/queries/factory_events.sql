-- name: InsertFactoryEvent :exec
INSERT INTO factory_events (at, kind, connection, reason) VALUES (?, ?, ?, ?);

-- name: ListFactoryEvents :many
SELECT id, at, kind, connection, reason FROM factory_events
WHERE at >= sqlc.arg(since)
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(max_events);
