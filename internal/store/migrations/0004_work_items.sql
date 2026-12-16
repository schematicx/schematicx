CREATE TABLE work_items (
    id INTEGER PRIMARY KEY,
    factory TEXT NOT NULL,
    letter TEXT NOT NULL,
    number INTEGER NOT NULL,
    -- GitHub treats owner/repo case-insensitively, so Acme/Widgets and acme/widgets are one repository.
    repo TEXT NOT NULL COLLATE NOCASE,
    issue_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    author TEXT NOT NULL,
    issue_created_at TEXT NOT NULL,
    station TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (letter, number),
    UNIQUE (repo, issue_number)
);

-- Keyed by letter, not factory: a letter moved to another factory goes on counting, so no reference is reused.
CREATE TABLE letter_counters (
    letter TEXT PRIMARY KEY,
    last_number INTEGER NOT NULL
);
