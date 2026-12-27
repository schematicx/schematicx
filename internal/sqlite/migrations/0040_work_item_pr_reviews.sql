-- The reviewers of the work item's pull request and their state as GitHub last gave them, a JSON array; NULL until read.
ALTER TABLE work_items ADD COLUMN pr_reviews TEXT;
