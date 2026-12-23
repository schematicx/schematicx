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

-- name: ReviewIDStored :one
SELECT EXISTS (SELECT 1 FROM run_reviews WHERE review_id = ?);
