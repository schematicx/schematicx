-- The review comments a person_reply wait already woke its agent for, by GitHub node id, so a comment that is still
-- the last of its thread after the agent finished again does not wake it a second time.
CREATE TABLE answered_comments (
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    comment_id   TEXT    NOT NULL,
    PRIMARY KEY (work_item_id, comment_id)
);
