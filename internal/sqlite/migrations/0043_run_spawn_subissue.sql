-- spawn_subissue is the number of the sub-issue a spawned run builds, as its spawner gave it, 0 when none was given.
ALTER TABLE runs ADD COLUMN spawn_subissue INTEGER NOT NULL DEFAULT 0;
