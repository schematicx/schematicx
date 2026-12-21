-- name: InsertWorkItemHistory :execrows
INSERT INTO work_item_history (work_item_id, at, connection_name, action, reason, detail)
SELECT id, sqlc.arg(at), sqlc.arg(connection_name), sqlc.arg(action), sqlc.arg(reason), sqlc.arg(detail)
FROM work_items WHERE letter = sqlc.arg(letter) AND number = sqlc.arg(number);

-- name: WorkItemHistory :many
SELECT work_item_history.at, work_item_history.connection_name, work_item_history.action, work_item_history.reason,
    work_item_history.detail
FROM work_item_history JOIN work_items ON work_items.id = work_item_history.work_item_id
WHERE work_items.letter = ? AND work_items.number = ?
ORDER BY work_item_history.id;

-- name: InsertRunWorkItemHistory :execrows
INSERT INTO work_item_history (work_item_id, at, connection_name, action, reason, detail)
SELECT runs.work_item_id, sqlc.arg(at), sqlc.arg(connection_name), sqlc.arg(action), sqlc.arg(reason), sqlc.arg(detail)
FROM runs WHERE runs.id = sqlc.arg(run_id);
