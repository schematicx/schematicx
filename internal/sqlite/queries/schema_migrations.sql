-- name: AppliedMigrations :many
SELECT version FROM schema_migrations ORDER BY version;

-- name: RecordMigration :exec
INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?);

-- name: LatestMigration :one
SELECT CAST(COALESCE(MAX(version), 0) AS INTEGER) AS version FROM schema_migrations;
