-- pr_next_read is when to read next whether a work item's PR is merged, for its ticket's move to done, '' for at once;
-- a PR recorded later clears it.
ALTER TABLE work_items ADD COLUMN pr_next_read TEXT NOT NULL DEFAULT '';
