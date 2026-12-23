-- read_head is the commit the run last read, its checkout's HEAD or the PR head a read_pr showed, which a passing
-- review must still find as the PR's head; empty while the run has read none.
ALTER TABLE runs ADD COLUMN read_head TEXT NOT NULL DEFAULT '';
