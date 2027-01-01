-- A state write names the station whose status it moves the ticket to, so that a work item sent back to a station
-- moves its ticket there again: an in progress write is kept unless the work item's latest state write is to the same
-- station, which the queries check, and the done write stays one per work item.
ALTER TABLE ticket_writes ADD COLUMN station TEXT NOT NULL DEFAULT '';
UPDATE ticket_writes SET station = (SELECT w.station FROM work_items w WHERE w.id = ticket_writes.work_item_id)
WHERE kind = 'state' AND state = 'in_progress' AND status = 'pending';
DROP INDEX ticket_writes_state;
CREATE UNIQUE INDEX ticket_writes_done ON ticket_writes (work_item_id) WHERE kind = 'state' AND state = 'done';
CREATE INDEX ticket_writes_state ON ticket_writes (work_item_id, id) WHERE kind = 'state';
