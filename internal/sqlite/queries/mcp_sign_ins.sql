-- name: AddMCPSignIn :exec
INSERT INTO mcp_sign_ins (state_sha256, server, expires_at) VALUES (?, ?, ?);

-- name: ReceiveMCPSignInCode :execrows
UPDATE mcp_sign_ins SET code = ?
WHERE state_sha256 = ? AND code IS NULL AND refusal IS NULL AND expires_at > ?;

-- name: ReceiveMCPSignInRefusal :execrows
UPDATE mcp_sign_ins SET refusal = ?
WHERE state_sha256 = ? AND code IS NULL AND refusal IS NULL AND expires_at > ?;

-- name: TakeMCPSignInAnswer :one
DELETE FROM mcp_sign_ins WHERE state_sha256 = ? AND (code IS NOT NULL OR refusal IS NOT NULL)
RETURNING code, refusal;

-- name: DeleteMCPSignIn :exec
DELETE FROM mcp_sign_ins WHERE state_sha256 = ?;
