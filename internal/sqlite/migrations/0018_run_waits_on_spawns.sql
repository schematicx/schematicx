-- A waiting run waits either for the person's reply to its question or, with waits_on_spawns 1, for every run it
-- spawned and has not collected yet to end; a person cannot reply to the latter.
ALTER TABLE runs ADD COLUMN waits_on_spawns INTEGER NOT NULL DEFAULT 0;
