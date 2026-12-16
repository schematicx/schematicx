-- What the agent handed in through finish when the run ended done: the summary ending in its Next line, the short
-- phrase, the outcome it chose (empty at a station with one exit) and the station the run's exit leads to.
ALTER TABLE runs ADD COLUMN finish_summary TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_short TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_next TEXT NOT NULL DEFAULT '';
