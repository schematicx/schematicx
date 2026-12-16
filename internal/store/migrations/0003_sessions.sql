CREATE TABLE sessions (
    sha256 TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    last_used_at TEXT NOT NULL
);
