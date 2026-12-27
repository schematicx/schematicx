-- What happened to the whole factory rather than to one work item: each pause and resume, with the connection that
-- did it and why. The pause itself is kept only in memory; this is its record for the activity feed.
CREATE TABLE factory_events (
    id INTEGER PRIMARY KEY,
    at TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('paused', 'resumed')),
    connection TEXT NOT NULL,
    reason TEXT NOT NULL
);

CREATE INDEX factory_events_at ON factory_events (at);
