-- name: InsertRunReview :exec
INSERT INTO run_reviews (run_id, identity, login, verdict, commit_sha, review_id, url, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: RunReview :one
SELECT identity, login, verdict, commit_sha, review_id, url, created_at
FROM run_reviews
WHERE run_id = ? AND commit_sha = ?;
