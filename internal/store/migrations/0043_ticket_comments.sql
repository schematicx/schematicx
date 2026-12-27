-- The comments the engine posted to tickets, per ticket per work item: a post is its kind (such as skip) and the
-- SHA-256 of its markdown, so a retried post is found and a new post of the same kind is not. Not every tracker can
-- refuse a comment posted twice, so a retried post looks here first. A post is settled once the step it belongs to,
-- such as closing a skipped sub-issue, is done: the same comment posted after that, as for a skip after a reopen, is
-- a new post.
CREATE TABLE ticket_comments (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    -- GitHub treats owner/repo case-insensitively, as in tickets.
    ticket_key TEXT NOT NULL COLLATE NOCASE,
    kind TEXT NOT NULL,
    markdown_sha256 TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    settled_at TEXT
);

CREATE UNIQUE INDEX ticket_comments_unsettled ON ticket_comments (ticket_key, kind, markdown_sha256, work_item_id)
WHERE settled_at IS NULL;
