-- A scheduled work item has no GitHub issue: it stores issue number 0 and scheduled_by names the station that
-- scheduled it, NULL for an item admitted from an issue. One repo and issue still make one work item, but any number
-- of scheduled items share issue 0, so the unique constraint becomes a partial index, which needs a table rebuild.
-- runs, answered_comments and the other tables keep referencing work_items by name; dropping it with deferred foreign
-- keys counts their rows as violations, and putting every row back under the same id clears them before commit.
PRAGMA defer_foreign_keys = ON;

CREATE TEMP TABLE work_items_copy AS SELECT * FROM work_items;

DROP TABLE work_items;

CREATE TABLE work_items (
    id INTEGER PRIMARY KEY,
    factory TEXT NOT NULL,
    letter TEXT NOT NULL,
    number INTEGER NOT NULL,
    -- GitHub treats owner/repo case-insensitively, so Acme/Widgets and acme/widgets are one repository.
    repo TEXT NOT NULL COLLATE NOCASE,
    issue_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    author TEXT NOT NULL,
    issue_created_at TEXT NOT NULL,
    station TEXT NOT NULL,
    created_at TEXT NOT NULL,
    seq INTEGER NOT NULL DEFAULT 0,
    branch_made INTEGER NOT NULL DEFAULT 0,
    pr_number INTEGER,
    pr_url TEXT,
    wait_for TEXT NOT NULL DEFAULT '',
    wait_next TEXT NOT NULL DEFAULT '',
    wait_outcome TEXT NOT NULL DEFAULT '',
    wait_run_id INTEGER REFERENCES runs (id),
    scheduled_by TEXT,
    UNIQUE (letter, number)
);

INSERT INTO work_items (
    id, factory, letter, number, repo, issue_number, title, body, author, issue_created_at, station, created_at, seq,
    branch_made, pr_number, pr_url, wait_for, wait_next, wait_outcome, wait_run_id
)
SELECT
    id, factory, letter, number, repo, issue_number, title, body, author, issue_created_at, station, created_at, seq,
    branch_made, pr_number, pr_url, wait_for, wait_next, wait_outcome, wait_run_id
FROM work_items_copy;

DROP TABLE work_items_copy;

CREATE UNIQUE INDEX work_items_issue ON work_items (repo, issue_number) WHERE issue_number <> 0;

CREATE INDEX work_items_scheduled ON work_items (factory, scheduled_by, repo) WHERE scheduled_by IS NOT NULL;

-- When a station's schedule last ticked for a repo, so a restart neither repeats nor loses a tick.
CREATE TABLE scheduled_ticks (
    factory TEXT NOT NULL,
    station TEXT NOT NULL,
    repo TEXT NOT NULL COLLATE NOCASE,
    last_tick TEXT NOT NULL,
    PRIMARY KEY (factory, station, repo)
);
