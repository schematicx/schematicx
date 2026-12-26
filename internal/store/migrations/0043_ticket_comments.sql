-- The comments the engine posted to tickets, one per kind (such as skip) per ticket per work item. Not every tracker
-- can refuse a comment posted twice, so a retried post looks here first.
CREATE TABLE ticket_comments (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    -- GitHub treats owner/repo case-insensitively, as in tickets.
    ticket_key TEXT NOT NULL COLLATE NOCASE,
    kind TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    UNIQUE (ticket_key, kind, work_item_id)
);
