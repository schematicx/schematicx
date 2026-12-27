-- reviewed_head is the PR's head commit when a review run passed, which the merge gates check is still the head;
-- empty for every other run.
ALTER TABLE runs ADD COLUMN reviewed_head TEXT NOT NULL DEFAULT '';
