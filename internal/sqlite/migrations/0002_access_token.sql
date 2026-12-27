CREATE TABLE access_token (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    sha256 TEXT NOT NULL,
    created_at TEXT NOT NULL
);
