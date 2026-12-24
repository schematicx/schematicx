-- Each review request keeps the reviewer, tries and interval its repo.yaml named when it was posted, so whether a hold
-- has spent its tries is read from the rows alone. Rows from before carry no tries and never make a hold spent.
ALTER TABLE review_requests ADD COLUMN reviewer TEXT NOT NULL DEFAULT '';
ALTER TABLE review_requests ADD COLUMN tries INTEGER NOT NULL DEFAULT 0;
ALTER TABLE review_requests ADD COLUMN every_seconds INTEGER NOT NULL DEFAULT 0;

-- A verdict, approve or request changes, the engine saw the reviewer give on the head of a held work item's PR after
-- the hold had spent its review requests. wait_run_id is the held run.
CREATE TABLE reviewer_verdicts (
    id INTEGER PRIMARY KEY,
    wait_run_id INTEGER NOT NULL REFERENCES runs (id),
    reviewer TEXT NOT NULL,
    head_sha TEXT NOT NULL,
    seen_at TEXT NOT NULL,
    UNIQUE (wait_run_id, head_sha)
);
