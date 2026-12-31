-- A write to a work item's ticket in its tracker, kept from before it is sent until the tracker takes it or it is given
-- up, so that one that failed is tried again, also after a restart. A state write holds state, one per work item and
-- state; a comment holds text, and sent and tracker_comment_id tell whether and as what the tracker took it.
-- next_try is when to try a pending write again, '' for at once.
CREATE TABLE ticket_writes (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    kind TEXT NOT NULL CHECK (kind IN ('state', 'comment')),
    state TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'given_up')),
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    next_try TEXT NOT NULL DEFAULT '',
    sent INTEGER NOT NULL DEFAULT 0,
    tracker_comment_id TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX ticket_writes_state ON ticket_writes (work_item_id, kind, state) WHERE kind = 'state';
CREATE INDEX ticket_writes_pending ON ticket_writes (status, id) WHERE status = 'pending';
