-- A run may wait as queued, such as a retry, until the runner starts it. SQLite cannot change a CHECK in place, so
-- runs is rebuilt; run_entries is rebuilt with it, as dropping runs under its foreign key would fail.
CREATE TABLE runs_new (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed')),
    failure_reason TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    ended_at TEXT,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE run_entries_new (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs_new (id),
    -- The work item's seq after this entry was added.
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    data TEXT NOT NULL CHECK (json_valid(data)),
    created_at TEXT NOT NULL
);

INSERT INTO runs_new (id, work_item_id, status, failure_reason, started_at, ended_at, input_tokens, output_tokens)
SELECT id, work_item_id, status, failure_reason, started_at, ended_at, input_tokens, output_tokens FROM runs;

INSERT INTO run_entries_new (id, run_id, seq, kind, data, created_at)
SELECT id, run_id, seq, kind, data, created_at FROM run_entries;

DROP TABLE run_entries;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
ALTER TABLE run_entries_new RENAME TO run_entries;

CREATE INDEX runs_work_item ON runs (work_item_id);
CREATE INDEX run_entries_run ON run_entries (run_id, seq);
