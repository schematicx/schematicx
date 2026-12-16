-- name: InsertSession :exec
INSERT INTO sessions (sha256, created_at, last_used_at) VALUES (?, ?, ?);

-- name: SessionLastUsedAt :one
SELECT last_used_at FROM sessions WHERE sha256 = ?;

-- name: TouchSession :exec
UPDATE sessions SET last_used_at = ? WHERE sha256 = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE sha256 = ?;

-- name: DeleteAllSessions :exec
DELETE FROM sessions;
