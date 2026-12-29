-- name: AddMCPSignIn :exec
INSERT INTO mcp_sign_ins (state_sha256, server, expires_at) VALUES (?, ?, ?);

-- name: ReceiveMCPSignInCode :execrows
UPDATE mcp_sign_ins SET code = ?
WHERE state_sha256 = ? AND code IS NULL AND expires_at > ?;

-- name: TakeMCPSignInCode :one
DELETE FROM mcp_sign_ins WHERE state_sha256 = ? AND code IS NOT NULL RETURNING code;

-- name: DeleteMCPSignIn :exec
DELETE FROM mcp_sign_ins WHERE state_sha256 = ?;
