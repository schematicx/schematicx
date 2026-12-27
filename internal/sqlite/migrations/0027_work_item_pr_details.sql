-- The title and added and deleted lines of the work item's pull request as GitHub last gave them; NULL until known.
ALTER TABLE work_items ADD COLUMN pr_title TEXT;
ALTER TABLE work_items ADD COLUMN pr_additions INTEGER;
ALTER TABLE work_items ADD COLUMN pr_deletions INTEGER;
