-- name: SetAccessToken :exec
INSERT INTO access_token (id, sha256, created_at) VALUES (1, ?, ?)
ON CONFLICT(id) DO UPDATE SET sha256 = excluded.sha256, created_at = excluded.created_at;

-- name: AccessTokenHash :one
SELECT sha256 FROM access_token WHERE id = 1;
