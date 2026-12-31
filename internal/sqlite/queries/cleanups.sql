-- name: AddCleanup :one
INSERT INTO cleanups (work_item, repo, run_id, spawn_run_id, kind, keep_work, claim_branch, next_try, created_at)
VALUES (sqlc.arg(work_item), sqlc.arg(repo), sqlc.arg(run_id), sqlc.arg(spawn_run_id), sqlc.arg(kind),
    sqlc.arg(keep_work), sqlc.arg(claim_branch), sqlc.arg(next_try), sqlc.arg(created_at))
RETURNING id;

-- name: ListDueCleanups :many
SELECT id, work_item, repo, run_id, spawn_run_id, kind, keep_work, claim_branch, attempts, next_try, last_error, created_at
FROM cleanups WHERE next_try <= sqlc.arg(now) ORDER BY id;

-- name: ListCleanups :many
SELECT id, work_item, repo, run_id, spawn_run_id, kind, keep_work, claim_branch, attempts, next_try, last_error, created_at
FROM cleanups ORDER BY id;

-- name: DeleteCleanup :exec
DELETE FROM cleanups WHERE id = sqlc.arg(id);

-- name: FailCleanup :exec
UPDATE cleanups SET attempts = attempts + 1, last_error = sqlc.arg(last_error), next_try = sqlc.arg(next_try)
WHERE id = sqlc.arg(id);

-- name: CleanupSuperseded :one
SELECT CAST(
    EXISTS (
        SELECT 1 FROM runs r WHERE r.status = 'running' AND (
            c.kind = 'remove_leftovers'
            OR (c.kind = 'release_tmp' AND r.id = c.run_id)
            OR (c.kind IN ('release', 'remove') AND r.id = CASE c.spawn_run_id WHEN 0 THEN c.run_id ELSE c.spawn_run_id END)
        )
    )
    OR (c.kind IN ('release', 'remove') AND c.spawn_run_id = 0 AND c.repo <> '' AND EXISTS (
        SELECT 1 FROM runs later
        WHERE later.work_item_id = (SELECT own.work_item_id FROM runs own WHERE own.id = c.run_id)
            AND later.parent_run_id IS NULL AND later.id > c.run_id AND later.status <> 'queued'
    ))
AS INTEGER) AS superseded
FROM cleanups c WHERE c.id = sqlc.arg(id);
