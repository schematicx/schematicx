-- The comments the engine posted to tickets, one per post per ticket per work item: a post is its kind (such as skip)
-- and the SHA-256 of its markdown, so a retried post is found and a new post of the same kind is not. Not every tracker
-- can refuse a comment posted twice, so a retried post looks here first.
CREATE TABLE ticket_comments (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    -- GitHub treats owner/repo case-insensitively, as in tickets.
    ticket_key TEXT NOT NULL COLLATE NOCASE,
    kind TEXT NOT NULL,
    markdown_sha256 TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    UNIQUE (ticket_key, kind, markdown_sha256, work_item_id)
);
