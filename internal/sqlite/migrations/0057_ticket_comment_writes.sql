-- A comment write names the link it is about, such as its PR's URL: there is one per work item and link, and it is
-- found by that link among the ticket's comments when the tracker's answer to it was lost.
ALTER TABLE ticket_writes ADD COLUMN link TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX ticket_writes_comment ON ticket_writes (work_item_id, link) WHERE kind = 'comment';
