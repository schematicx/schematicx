-- When the work item's current hold began. A wait settled into another wait station is held again by the same run, so
-- the run's end is not the start of that later hold; review requests and verdicts count from held_at on.
ALTER TABLE work_items ADD COLUMN held_at TEXT;

UPDATE work_items SET held_at = (SELECT ended_at FROM runs WHERE runs.id = work_items.wait_run_id)
WHERE wait_run_id IS NOT NULL;
