-- name: FactoryLayout :one
SELECT layout FROM factory_layouts WHERE factory = ?;

-- name: SaveFactoryLayout :exec
INSERT INTO factory_layouts (factory, layout, updated_at) VALUES (?, ?, ?)
ON CONFLICT(factory) DO UPDATE SET layout = excluded.layout, updated_at = excluded.updated_at;

-- name: DeleteFactoryLayout :exec
DELETE FROM factory_layouts WHERE factory = ?;
