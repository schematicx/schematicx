-- Posts to GitHub kept from before they are sent until GitHub answers, so one whose answer was lost is looked for
-- before it is sent again. attempt is the random id the issue's text carries, and after_key the key of the
-- repo's newest issue or pull request before the creation, '' for none. after_id is the id of the newest comment on the
-- pull request before the post.
CREATE TABLE subissue_attempts (
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    title TEXT NOT NULL,
    attempt TEXT NOT NULL,
    after_key TEXT NOT NULL,
    PRIMARY KEY (work_item_id, title)
);
CREATE TABLE comment_attempts (
    run_id INTEGER NOT NULL REFERENCES runs (id),
    pr INTEGER NOT NULL,
    text TEXT NOT NULL,
    after_id INTEGER NOT NULL,
    PRIMARY KEY (run_id, pr, text)
);
