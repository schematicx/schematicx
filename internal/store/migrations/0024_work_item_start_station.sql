-- The station a work item was admitted at from a labelled issue; NULL for a scheduled item or one admitted before.
ALTER TABLE work_items ADD COLUMN start_station TEXT;
