-- A spawned run is a helper agent another run started through spawn on the same work item: parent_run_id is the
-- spawner's run, NULL for a run on the work item's main line, whose runs alone decide its state. parent_station and
-- parent_number are the spawner's agent, depth is 0 on the main line and one above the spawner's for a spawn, and
-- collected is 1 once the spawner has taken the spawn's result.
ALTER TABLE runs ADD COLUMN parent_run_id INTEGER REFERENCES runs (id);
ALTER TABLE runs ADD COLUMN parent_station TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN parent_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN spawn_title TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN spawn_message TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN depth INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN collected INTEGER NOT NULL DEFAULT 0;
