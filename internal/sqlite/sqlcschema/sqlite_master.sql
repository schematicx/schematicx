-- SQLite's own catalog table, declared only so sqlc can check queries that read it; never applied to a database.
CREATE TABLE sqlite_master (
    type TEXT NOT NULL,
    name TEXT NOT NULL,
    tbl_name TEXT NOT NULL,
    rootpage INTEGER NOT NULL,
    sql TEXT
);
