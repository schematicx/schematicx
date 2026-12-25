-- When the work item's current hold began. A wait settled into another wait station is held again by the same run, so
-- the run's end is not the start of that later hold; review requests and verdicts count from held_at on.
ALTER TABLE work_items ADD COLUMN held_at TEXT;

-- Earlier versions recorded no time for a move into a wait station, so a hold's start is unknown; the migration's
-- time, rounded up to the next second, is never earlier than it, so no review request comes before a full interval.
UPDATE work_items SET held_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '+1 second') WHERE wait_run_id IS NOT NULL;
