-- name: CreateJob :one
INSERT INTO jobs (run_id, request, created_at) VALUES (sqlc.arg(run_id), sqlc.arg(request), sqlc.arg(created_at))
RETURNING id;

-- name: TakeJob :one
UPDATE jobs SET holder = sqlc.arg(holder), lease_until = sqlc.arg(lease_until)
WHERE id = (
    SELECT o.id FROM jobs o WHERE o.holder = '' AND o.ended = 0 AND o.run_id IN (sqlc.slice(run_ids)) ORDER BY o.id LIMIT 1
)
RETURNING id, run_id, request;

-- name: GetJob :one
SELECT id, run_id, request, holder, lease_until, last_report, ended, created_at FROM jobs WHERE id = sqlc.arg(id);

-- name: AdvanceJobReport :execrows
UPDATE jobs SET last_report = sqlc.arg(number)
WHERE id = sqlc.arg(id) AND last_report = sqlc.arg(number) - 1 AND ended = 0;

-- name: EndJob :exec
UPDATE jobs SET ended = 1 WHERE id = sqlc.arg(id);

-- name: ListJobsOfRun :many
SELECT id, run_id, request, holder, lease_until, last_report, ended, created_at FROM jobs
WHERE run_id = sqlc.arg(run_id) ORDER BY id;

-- name: ExtendJobLease :execrows
UPDATE jobs SET lease_until = sqlc.arg(lease_until)
WHERE id = sqlc.arg(id) AND holder = sqlc.arg(holder) AND holder <> '' AND ended = 0;

-- name: ListLapsedJobs :many
SELECT id, run_id, request, holder, lease_until, last_report, ended, created_at FROM jobs
WHERE holder <> '' AND ended = 0 AND lease_until < sqlc.arg(at) ORDER BY id;
