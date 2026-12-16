-- name: NextWorkItemNumber :one
INSERT INTO letter_counters (letter, last_number) VALUES (?, 1)
ON CONFLICT (letter) DO UPDATE SET last_number = last_number + 1
RETURNING last_number;

-- name: InsertWorkItem :exec
INSERT INTO work_items (
    factory, letter, number, repo, issue_number, title, body, author, issue_created_at, station, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: HasWorkItem :one
SELECT EXISTS (SELECT 1 FROM work_items WHERE repo = ? AND issue_number = ?);

-- name: ListWorkItems :many
SELECT * FROM work_items ORDER BY created_at DESC, id DESC;
