-- A job is one agent turn of a run, handed to a runner, which sends its output back as reports numbered from 1.
-- request is the turn's runner.TurnRequest as JSON. holder and lease_until are '' until a runner takes the job;
-- last_report is the number of the last report stored, 0 before the first. ended is 1 once the last report is stored.
CREATE TABLE jobs (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs (id),
    request TEXT NOT NULL CHECK (json_valid(request)),
    holder TEXT NOT NULL DEFAULT '',
    lease_until TEXT NOT NULL DEFAULT '',
    last_report INTEGER NOT NULL DEFAULT 0,
    ended INTEGER NOT NULL DEFAULT 0 CHECK (ended IN (0, 1)),
    created_at TEXT NOT NULL
);

CREATE INDEX jobs_run ON jobs (run_id);

CREATE INDEX jobs_untaken ON jobs (id) WHERE holder = '' AND ended = 0;
