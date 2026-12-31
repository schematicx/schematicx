-- pr_closed is 1 once an ended work item's PR was read closed without a merge, so its ticket's move to done no longer
-- waits for that PR; a PR recorded later clears it.
ALTER TABLE work_items ADD COLUMN pr_closed INTEGER NOT NULL DEFAULT 0;
