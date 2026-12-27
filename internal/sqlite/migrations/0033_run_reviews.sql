-- A review a run posted on its work item's pull request, kept by the engine because GitHub's copy can change: a ruleset
-- that dismisses stale approvals dismisses it after the next push. identity is the posts_as name, '' for the main
-- token; login is the GitHub login it posted as.
CREATE TABLE run_reviews (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs (id),
    identity TEXT NOT NULL,
    login TEXT NOT NULL,
    verdict TEXT NOT NULL,
    commit_sha TEXT NOT NULL,
    review_id INTEGER NOT NULL,
    url TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (run_id, commit_sha)
);
