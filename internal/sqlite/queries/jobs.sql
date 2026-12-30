-- name: CreateJob :one
INSERT INTO jobs (run_id, request, created_at) VALUES (sqlc.arg(run_id), sqlc.arg(request), sqlc.arg(created_at))
RETURNING id;

-- name: TakeJob :one
UPDATE jobs SET holder = sqlc.arg(holder), lease_until = sqlc.arg(lease_until)
WHERE id = (
    SELECT o.id FROM jobs o
    WHERE o.kind = 'turn' AND o.holder = '' AND o.ended = 0 AND o.run_id IN (sqlc.slice(run_ids)) ORDER BY o.id LIMIT 1
)
RETURNING id, run_id, request;

-- name: GetJob :one
SELECT id, run_id, kind, work_item, request, answer, deadline, holder, lease_until, last_report, ended, created_at FROM jobs WHERE id = sqlc.arg(id);

-- name: AdvanceJobReport :execrows
UPDATE jobs SET last_report = sqlc.arg(number)
WHERE id = sqlc.arg(id) AND last_report = sqlc.arg(number) - 1 AND ended = 0;

-- name: UntakeJob :exec
UPDATE jobs SET holder = '', lease_until = '' WHERE id = sqlc.arg(id) AND holder = sqlc.arg(holder) AND ended = 0;

-- name: EndJob :exec
UPDATE jobs SET ended = 1 WHERE id = sqlc.arg(id);

-- name: ListJobsOfRun :many
SELECT id, run_id, kind, work_item, request, answer, deadline, holder, lease_until, last_report, ended, created_at FROM jobs
WHERE run_id = sqlc.arg(run_id) ORDER BY id;

-- name: ExtendJobLease :execrows
UPDATE jobs SET lease_until = sqlc.arg(lease_until)
WHERE id = sqlc.arg(id) AND holder = sqlc.arg(holder) AND holder <> '' AND ended = 0;

-- name: EndUnresumableJobs :exec
UPDATE jobs SET ended = 1
WHERE ended = 0 AND (
    kind <> 'turn' OR holder = ''
    OR NOT EXISTS (SELECT 1 FROM runs WHERE runs.id = jobs.run_id AND runs.status IN ('running', 'waiting'))
);

-- name: ListResumableJobs :many
SELECT jobs.id, jobs.run_id, jobs.holder, jobs.last_report, jobs.request FROM jobs
JOIN runs ON runs.id = jobs.run_id
WHERE jobs.kind = 'turn' AND jobs.holder <> '' AND jobs.ended = 0 AND runs.status IN ('running', 'waiting')
ORDER BY jobs.id;

-- name: CreateActionJob :one
INSERT INTO jobs (run_id, kind, work_item, request, deadline, created_at)
VALUES (sqlc.arg(run_id), 'action', sqlc.arg(work_item), sqlc.arg(request), sqlc.arg(deadline), sqlc.arg(created_at))
RETURNING id;

-- name: TakeActionJob :one
UPDATE jobs SET holder = sqlc.arg(holder)
WHERE id = (
    SELECT o.id FROM jobs o
    WHERE o.kind = 'action' AND o.holder = '' AND o.ended = 0 AND o.work_item IN (sqlc.slice(work_items))
    ORDER BY o.id LIMIT 1
)
RETURNING id, run_id, work_item, request, deadline;

-- name: AnswerActionJob :execrows
UPDATE jobs SET answer = sqlc.arg(answer), ended = 1
WHERE id = sqlc.arg(id) AND kind = 'action' AND holder = sqlc.arg(holder) AND holder <> '' AND ended = 0
    AND deadline > sqlc.arg(at);

-- name: RunEnded :one
SELECT CAST(status IN ('done', 'failed') AS INTEGER) AS ended FROM runs WHERE id = sqlc.arg(id);
