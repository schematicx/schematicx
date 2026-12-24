-- name: AddReviewRequest :exec
INSERT INTO review_requests (work_item_id, wait_run_id, repo, posted_at)
SELECT work_item_id, sqlc.arg(wait_run_id), sqlc.arg(repo), sqlc.arg(posted_at)
FROM runs WHERE runs.id = sqlc.arg(wait_run_id);

-- name: ListReviewRequestsOfRun :many
SELECT posted_at FROM review_requests
WHERE wait_run_id = sqlc.arg(wait_run_id)
ORDER BY posted_at, id;

-- name: LatestReviewRequestOfRepo :one
SELECT posted_at FROM review_requests
WHERE repo = sqlc.arg(repo) COLLATE NOCASE
ORDER BY posted_at DESC, id DESC
LIMIT 1;
