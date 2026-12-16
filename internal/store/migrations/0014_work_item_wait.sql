-- A work item held at its station after its agent finished, until what the station waits_for happens: the value,
-- the exit the agent chose (the station it leads to and the outcome), and the run that finished. Empty, and NULL, while
-- the work item is not held.
ALTER TABLE work_items ADD COLUMN wait_for TEXT NOT NULL DEFAULT '';
ALTER TABLE work_items ADD COLUMN wait_next TEXT NOT NULL DEFAULT '';
ALTER TABLE work_items ADD COLUMN wait_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE work_items ADD COLUMN wait_run_id INTEGER REFERENCES runs (id);
