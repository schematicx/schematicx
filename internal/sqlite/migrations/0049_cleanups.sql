-- A clean-up is a folder removal the engine owes a runner, kept until it is carried out: kind names the runner.Work
-- method, work_item, repo, run_id, spawn_run_id and keep_work its folder, '' and 0 where kind takes none. A clean-up
-- that failed, or whose answer was lost, is tried again at next_try; attempts counts the tries and last_error holds the
-- latest failure. claim_branch has a removal of the main line's worktree first read it for a branch the run may have
-- made without recording it.
CREATE TABLE cleanups (
    id INTEGER PRIMARY KEY,
    work_item TEXT NOT NULL DEFAULT '',
    repo TEXT NOT NULL DEFAULT '',
    run_id INTEGER NOT NULL DEFAULT 0,
    spawn_run_id INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('release', 'release_tmp', 'remove', 'remove_leftovers', 'prune')),
    keep_work INTEGER NOT NULL DEFAULT 0 CHECK (keep_work IN (0, 1)),
    claim_branch INTEGER NOT NULL DEFAULT 0 CHECK (claim_branch IN (0, 1)),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_try TEXT NOT NULL,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX cleanups_next_try ON cleanups (next_try);

-- A clean-up of every run's folders, as removing the leftover temporary folders is, is an action of no run, so a job's
-- run_id is now 0 for none and no longer references runs. SQLite cannot drop a reference in place, so jobs is rebuilt.
CREATE TABLE jobs_new (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL,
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

INSERT INTO jobs_new (id, run_id, kind, work_item, request, answer, deadline, holder, lease_until, last_report, ended,
    created_at)
SELECT id, run_id, kind, work_item, request, answer, deadline, holder, lease_until, last_report, ended, created_at
FROM jobs;

DROP TABLE jobs;
ALTER TABLE jobs_new RENAME TO jobs;

CREATE INDEX jobs_run ON jobs (run_id);

CREATE INDEX jobs_untaken ON jobs (id) WHERE holder = '' AND ended = 0;
