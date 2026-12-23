-- name: SaveRunReview :exec
INSERT INTO run_reviews (run_id, identity, login, verdict, commit_sha, review_id, url, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (run_id, commit_sha) DO UPDATE SET
    identity = excluded.identity, login = excluded.login, verdict = excluded.verdict,
    review_id = excluded.review_id, url = excluded.url, created_at = excluded.created_at;

-- name: RunReview :one
SELECT identity, login, verdict, commit_sha, review_id, url, created_at
FROM run_reviews
WHERE run_id = ? AND commit_sha = ?;

-- name: DeleteRunReview :exec
DELETE FROM run_reviews WHERE run_id = ? AND commit_sha = ?;

-- name: LatestReviewVerdicts :many
-- The latest approve or request_changes each identity posted on the work item of run run_id, across its runs and commits;
-- a comment, or a review still being posted (review_id 0), decides nothing.
SELECT rr.identity, rr.verdict
FROM run_reviews rr
JOIN runs r ON r.id = rr.run_id
WHERE r.work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id))
    AND rr.review_id != 0 AND rr.verdict IN ('approve', 'request_changes')
    AND NOT EXISTS (
        SELECT 1
        FROM run_reviews later
        JOIN runs lr ON lr.id = later.run_id
        WHERE lr.work_item_id = r.work_item_id AND later.identity = rr.identity
            AND later.review_id != 0 AND later.verdict IN ('approve', 'request_changes')
            AND (later.created_at > rr.created_at OR (later.created_at = rr.created_at AND later.id > rr.id))
    )
ORDER BY rr.identity;
