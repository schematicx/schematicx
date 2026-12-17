-- cache_creation_tokens is the input written to the provider's cache, kept apart from input_tokens; codex reports none.
-- From 0025 on, claude's runs keep cache_read_tokens and cache_creation_tokens out of input_tokens; claude runs stored
-- before keep the input with both folded in.
ALTER TABLE runs ADD COLUMN cache_creation_tokens INTEGER NOT NULL DEFAULT 0;

-- pull_request_sizes is the changed lines of each merged pull request, measured at its merge commit.
CREATE TABLE pull_request_sizes (
    repo TEXT NOT NULL COLLATE NOCASE,
    number INTEGER NOT NULL CHECK (number > 0),
    merge_commit TEXT NOT NULL,
    title TEXT NOT NULL,
    merged_at TEXT NOT NULL,
    changed_lines INTEGER NOT NULL CHECK (changed_lines >= 0),
    PRIMARY KEY (repo, number)
);
