-- A job is now of one of two kinds: a turn, as before, or an action, one folder or git action for the work item ref
-- work_item, carried out by the runner holding its folder. An action's request is its runner.ActionRequest as JSON,
-- answer its runner.ActionAnswer as JSON, NULL until answered, and deadline when the engine stops waiting for the
-- answer, as a lease end. SQLite cannot add a CHECK in place, so jobs is rebuilt.
CREATE TABLE jobs_new (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs (id),
    kind TEXT NOT NULL DEFAULT 'turn' CHECK (kind IN ('turn', 'action')),
    work_item TEXT NOT NULL DEFAULT '',
    request TEXT NOT NULL CHECK (json_valid(request)),
    answer TEXT CHECK (answer IS NULL OR json_valid(answer)),
    deadline TEXT NOT NULL DEFAULT '',
    holder TEXT NOT NULL DEFAULT '',
    lease_until TEXT NOT NULL DEFAULT '',
    last_report INTEGER NOT NULL DEFAULT 0,
    ended INTEGER NOT NULL DEFAULT 0 CHECK (ended IN (0, 1)),
    created_at TEXT NOT NULL
);

INSERT INTO jobs_new (id, run_id, request, holder, lease_until, last_report, ended, created_at)
SELECT id, run_id, request, holder, lease_until, last_report, ended, created_at FROM jobs;

DROP TABLE jobs;
ALTER TABLE jobs_new RENAME TO jobs;

CREATE INDEX jobs_run ON jobs (run_id);

CREATE INDEX jobs_untaken ON jobs (id) WHERE holder = '' AND ended = 0;
