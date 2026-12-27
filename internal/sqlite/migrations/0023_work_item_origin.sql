-- The factory and station whose agent filed the work item's issue; NULL for an issue it did not file.
ALTER TABLE work_items ADD COLUMN origin_factory TEXT;
ALTER TABLE work_items ADD COLUMN origin_station TEXT;
