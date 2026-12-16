-- A run may wait for the person's reply to its agent's question. SQLite cannot change a CHECK in place, so runs is
-- rebuilt; run_entries is rebuilt with it, as dropping runs under its foreign key would fail. session_id is claude's
-- session, which the reply resumes, and question what the agent asked; both are empty until known.
CREATE TABLE runs_new (
    id INTEGER PRIMARY KEY,
    work_item_id INTEGER NOT NULL REFERENCES work_items (id),
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'waiting', 'done', 'failed')),
    failure_reason TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    ended_at TEXT,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    mcp_token_hash TEXT NOT NULL DEFAULT '',
    finish_summary TEXT NOT NULL DEFAULT '',
    finish_short TEXT NOT NULL DEFAULT '',
    finish_outcome TEXT NOT NULL DEFAULT '',
    finish_next TEXT NOT NULL DEFAULT '',
    station TEXT NOT NULL DEFAULT '',
    agent_number INTEGER NOT NULL DEFAULT 1,
    session_id TEXT NOT NULL DEFAULT '',
    question TEXT NOT NULL DEFAULT ''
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

INSERT INTO runs_new (id, work_item_id, status, failure_reason, started_at, ended_at, input_tokens, output_tokens,
    mcp_token_hash, finish_summary, finish_short, finish_outcome, finish_next, station, agent_number)
SELECT id, work_item_id, status, failure_reason, started_at, ended_at, input_tokens, output_tokens,
    mcp_token_hash, finish_summary, finish_short, finish_outcome, finish_next, station, agent_number
FROM runs;

INSERT INTO run_entries_new (id, run_id, seq, kind, data, created_at)
SELECT id, run_id, seq, kind, data, created_at FROM run_entries;

DROP TABLE run_entries;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
ALTER TABLE run_entries_new RENAME TO run_entries;

CREATE INDEX runs_work_item ON runs (work_item_id);
CREATE INDEX run_entries_run ON run_entries (run_id, seq);
CREATE INDEX runs_mcp_token_hash ON runs (mcp_token_hash);
