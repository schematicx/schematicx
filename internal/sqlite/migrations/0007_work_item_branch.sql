-- Set once a run made the work item's schematicx/<ref> branch, so only its later runs check out an existing branch of
-- that name; a first run finding one refuses it as someone else's.
ALTER TABLE work_items ADD COLUMN branch_made INTEGER NOT NULL DEFAULT 0;
