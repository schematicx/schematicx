-- name: InsertOAuthClient :exec
INSERT INTO oauth_clients (client_id, client_name, redirect_uris, created_at) VALUES (?, ?, ?, ?);

-- name: OAuthClient :one
SELECT client_id, client_name, redirect_uris FROM oauth_clients WHERE client_id = ?;

-- name: InsertOAuthRequest :exec
INSERT INTO oauth_requests (id_hash, client_id, redirect_uri, state, code_challenge, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: OAuthRequest :one
SELECT oauth_requests.client_id, oauth_clients.client_name, oauth_requests.redirect_uri, oauth_requests.state,
    oauth_requests.code_challenge, oauth_requests.created_at, oauth_requests.expires_at, oauth_requests.answered_at
FROM oauth_requests JOIN oauth_clients ON oauth_clients.client_id = oauth_requests.client_id
WHERE oauth_requests.id_hash = ?;

-- name: AnswerOAuthRequest :execrows
UPDATE oauth_requests SET answered_at = ? WHERE id_hash = ? AND answered_at IS NULL;

-- name: InsertConnection :one
INSERT INTO connections (name, client_id, tools, created_at, expires_at) VALUES (?, ?, ?, ?, ?) RETURNING id;

-- name: InsertOAuthCode :exec
INSERT INTO oauth_codes (code_hash, connection_id, client_id, redirect_uri, code_challenge, expires_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UseOAuthCode :execrows
UPDATE oauth_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL;

-- name: OAuthCode :one
SELECT oauth_codes.connection_id, oauth_codes.client_id, oauth_codes.redirect_uri, oauth_codes.code_challenge,
    oauth_codes.expires_at, connections.expires_at AS connection_expires_at
FROM oauth_codes JOIN connections ON connections.id = oauth_codes.connection_id
WHERE oauth_codes.code_hash = ?;

-- name: InsertConnectionToken :exec
INSERT INTO connection_tokens (token_hash, kind, connection_id, expires_at) VALUES (?, ?, ?, ?);

-- name: ConnectionToken :one
SELECT connection_tokens.kind, connection_tokens.connection_id, connection_tokens.expires_at,
    connections.name, connections.client_id, connections.tools, connections.created_at,
    connections.expires_at AS connection_expires_at
FROM connection_tokens JOIN connections ON connections.id = connection_tokens.connection_id
WHERE connection_tokens.token_hash = ?;

-- name: DeleteConnectionToken :execrows
DELETE FROM connection_tokens WHERE token_hash = ?;
