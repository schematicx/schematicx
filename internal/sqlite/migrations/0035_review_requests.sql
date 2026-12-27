-- A comment the engine posted, or tried to post, asking a repo's reviewer to review a held work item's pull request
-- again. wait_run_id is the held run; the rows stay after the hold ends.
CREATE TABLE review_requests (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    wait_run_id INTEGER NOT NULL REFERENCES runs (id),
    repo TEXT NOT NULL,
    posted_at TEXT NOT NULL
);

CREATE INDEX review_requests_wait_run ON review_requests (wait_run_id);

CREATE INDEX review_requests_repo_posted ON review_requests (repo, posted_at);
