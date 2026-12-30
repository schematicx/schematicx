-- A clean-up's id is never given again once it is deleted, so an engine still holding a carried-out clean-up finds it
-- gone instead of carrying out or deleting a later one stored under the same id. SQLite cannot add AUTOINCREMENT in
-- place, so cleanups is rebuilt.
CREATE TABLE cleanups_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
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

INSERT INTO cleanups_new (id, work_item, repo, run_id, spawn_run_id, kind, keep_work, claim_branch, attempts,
    next_try, last_error, created_at)
SELECT id, work_item, repo, run_id, spawn_run_id, kind, keep_work, claim_branch, attempts, next_try, last_error,
    created_at
FROM cleanups;

DROP TABLE cleanups;
ALTER TABLE cleanups_new RENAME TO cleanups;

CREATE INDEX cleanups_next_try ON cleanups (next_try);
