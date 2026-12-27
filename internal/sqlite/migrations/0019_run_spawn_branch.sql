-- spawn_branch is the local, never pushed branch a spawned run at a writing station works on, '' for a read-only spawn
-- and for a run on the main line.
ALTER TABLE runs ADD COLUMN spawn_branch TEXT NOT NULL DEFAULT '';
