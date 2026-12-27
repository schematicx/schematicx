-- 1 when the Retry that queued the run found its work item's issue text changed on GitHub.
ALTER TABLE runs ADD COLUMN issue_updated INTEGER NOT NULL DEFAULT 0;
