-- One more visit to station past its max_visits, granted for the work item whose main-line run run_id failed at that
-- limit. A granted failure does not start a fresh allowance as a plain retry does: it raises the limit by one.
CREATE TABLE visit_grants (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL UNIQUE REFERENCES runs (id),
    station TEXT NOT NULL
);
