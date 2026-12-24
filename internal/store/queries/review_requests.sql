-- name: AddReviewRequest :exec
INSERT INTO review_requests (work_item_id, wait_run_id, repo, posted_at, reviewer, tries, every_seconds)
SELECT work_item_id, sqlc.arg(wait_run_id), sqlc.arg(repo), sqlc.arg(posted_at), sqlc.arg(reviewer), sqlc.arg(tries),
    sqlc.arg(every_seconds)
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

-- name: AddReviewerVerdict :exec
INSERT INTO reviewer_verdicts (wait_run_id, reviewer, head_sha, seen_at)
VALUES (sqlc.arg(wait_run_id), sqlc.arg(reviewer), sqlc.arg(head_sha), sqlc.arg(seen_at))
ON CONFLICT (wait_run_id, head_sha) DO NOTHING;

-- name: ListReviewAskingOfHolds :many
-- The latest review request of the current hold of each run in wait_run_ids, with how many requests that hold got and
-- whether the engine saw the reviewer's verdict since. A request posted before the hold began belongs to an earlier
-- hold of the same run.
SELECT latest.wait_run_id, latest.reviewer, latest.tries, latest.every_seconds, latest.posted_at,
    (
        SELECT COUNT(*) FROM review_requests c
        WHERE c.wait_run_id = latest.wait_run_id AND c.posted_at > COALESCE(h.held_at, '')
    ) AS asked,
    EXISTS (
        SELECT 1 FROM reviewer_verdicts v WHERE v.wait_run_id = latest.wait_run_id AND v.seen_at >= latest.posted_at
    ) AS reviewed
FROM review_requests latest
JOIN work_items h ON h.wait_run_id = latest.wait_run_id
WHERE latest.wait_run_id IN (sqlc.slice(wait_run_ids))
    AND latest.posted_at > COALESCE(h.held_at, '')
    AND latest.id = (
        SELECT l.id FROM review_requests l WHERE l.wait_run_id = latest.wait_run_id
        ORDER BY l.posted_at DESC, l.id DESC LIMIT 1
    );
