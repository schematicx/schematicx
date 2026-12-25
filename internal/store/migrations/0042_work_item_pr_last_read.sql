-- For an ended work item: GitHub's updated_at of its open pull request at the last read, or 'closed' once a read found
-- it closed or missing, so the poll reads it again only when GitHub's list of open pull requests shows it changed.
ALTER TABLE work_items ADD COLUMN pr_last_read TEXT NOT NULL DEFAULT '';
