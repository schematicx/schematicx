-- The pull request open_pr opened or found for the work item's branch; NULL until it has one.
ALTER TABLE work_items ADD COLUMN pr_number INTEGER;
ALTER TABLE work_items ADD COLUMN pr_url TEXT;
