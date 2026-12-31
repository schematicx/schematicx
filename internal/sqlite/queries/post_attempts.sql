-- name: SaveSubissueAttempt :exec
INSERT INTO subissue_attempts (work_item_id, title, attempt)
SELECT runs.work_item_id, sqlc.arg(title), sqlc.arg(attempt) FROM runs WHERE runs.id = sqlc.arg(run_id);

-- name: SubissueAttempt :one
SELECT attempt FROM subissue_attempts
WHERE work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND title = sqlc.arg(title);

-- name: DeleteSubissueAttempt :exec
DELETE FROM subissue_attempts
WHERE work_item_id = (SELECT work_item_id FROM runs WHERE runs.id = sqlc.arg(run_id)) AND title = sqlc.arg(title);

-- name: SaveCommentAttempt :exec
INSERT INTO comment_attempts (run_id, pr, text, after_id, recorded)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (run_id, pr, text) DO UPDATE SET after_id = excluded.after_id, recorded = excluded.recorded;

-- name: CommentAttempt :one
SELECT after_id, recorded FROM comment_attempts WHERE run_id = ? AND pr = ? AND text = ?;

-- name: DeleteCommentAttempt :exec
DELETE FROM comment_attempts WHERE run_id = ? AND pr = ? AND text = ?;
