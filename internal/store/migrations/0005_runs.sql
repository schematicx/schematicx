-- The work item's change count: one more for each new run entry or run status change, so a reader can tell what it has.
ALTER TABLE work_items ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;

CREATE TABLE runs (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    status TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed')),
    failure_reason TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    ended_at TEXT,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX runs_work_item ON runs (work_item_id);

CREATE TABLE run_entries (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs (id),
    -- The work item's seq after this entry was added.
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    data TEXT NOT NULL CHECK (json_valid(data)),
    created_at TEXT NOT NULL
);

CREATE INDEX run_entries_run ON run_entries (run_id, seq);
