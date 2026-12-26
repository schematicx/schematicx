-- A ticket is the tracker's item a work item was admitted from, in a form common to every tracker. key is what people
-- read (owner/repo#12 for GitHub), tracker_id the tracker's own id, '' when unknown. state is to_do, in_progress or done.
CREATE TABLE tickets (
    id INTEGER PRIMARY KEY,
    tracker TEXT NOT NULL,
    -- GitHub treats owner/repo case-insensitively, so Acme/Widgets#1 and acme/widgets#1 are one ticket.
    key TEXT NOT NULL COLLATE NOCASE,
    tracker_id TEXT NOT NULL,
    url TEXT NOT NULL,
    title TEXT NOT NULL,
    text TEXT NOT NULL,
    author TEXT NOT NULL,
    created_at TEXT NOT NULL,
    state TEXT NOT NULL,
    UNIQUE (tracker, key)
);

-- Earlier versions read GitHub's issue id nowhere, so a backfilled ticket has no tracker_id.
INSERT INTO tickets (tracker, key, tracker_id, url, title, text, author, created_at, state)
SELECT 'github', repo || '#' || issue_number, '', 'https://github.com/' || repo || '/issues/' || issue_number, title,
    body, author, issue_created_at, CASE WHEN ended = 1 THEN 'done' ELSE 'in_progress' END
FROM work_items
WHERE issue_number <> 0
ORDER BY id;

-- issue_number, author and issue_created_at move to the ticket; title and body stay, as the text the next run works
-- from. Dropping columns needs a table rebuild: as in 0021, deferred foreign keys let every row come back under its id.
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
    -- NULL for a work item a station's schedule made.
    ticket_id INTEGER REFERENCES tickets (id),
    title TEXT NOT NULL,
    body TEXT NOT NULL,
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
    ended INTEGER NOT NULL DEFAULT 0,
    origin_factory TEXT,
    origin_station TEXT,
    start_station TEXT,
    pr_title TEXT,
    pr_additions INTEGER,
    pr_deletions INTEGER,
    held_at TEXT,
    review_head TEXT,
    pr_reviews TEXT,
    pr_reviews_final INTEGER NOT NULL DEFAULT 0,
    UNIQUE (letter, number)
);

INSERT INTO work_items (
    id, factory, letter, number, repo, ticket_id, title, body, station, created_at, seq, branch_made, pr_number, pr_url,
    wait_for, wait_next, wait_outcome, wait_run_id, scheduled_by, ended, origin_factory, origin_station, start_station,
    pr_title, pr_additions, pr_deletions, held_at, review_head, pr_reviews, pr_reviews_final
)
SELECT
    c.id, c.factory, c.letter, c.number, c.repo,
    (SELECT t.id FROM tickets t WHERE t.tracker = 'github' AND t.key = c.repo || '#' || c.issue_number),
    c.title, c.body, c.station, c.created_at, c.seq, c.branch_made, c.pr_number, c.pr_url, c.wait_for, c.wait_next,
    c.wait_outcome, c.wait_run_id, c.scheduled_by, c.ended, c.origin_factory, c.origin_station, c.start_station,
    c.pr_title, c.pr_additions, c.pr_deletions, c.held_at, c.review_head, c.pr_reviews, c.pr_reviews_final
FROM work_items_copy c;

DROP TABLE work_items_copy;

CREATE UNIQUE INDEX work_items_ticket ON work_items (ticket_id) WHERE ticket_id IS NOT NULL;

CREATE INDEX work_items_scheduled ON work_items (factory, scheduled_by, repo) WHERE scheduled_by IS NOT NULL;
