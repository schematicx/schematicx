-- The person's reply to a waiting run's question. replied_at is set while the reply waits for the runner to resume
-- the run with it, and cleared once the run is running again.
ALTER TABLE runs ADD COLUMN reply TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN replied_at TEXT;
