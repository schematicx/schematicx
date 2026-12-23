-- read_head is the PR's head commit when the run last read the PR through read_pr, which a passing review must still
-- find as the head; empty while the run has not read it.
ALTER TABLE runs ADD COLUMN read_head TEXT NOT NULL DEFAULT '';
