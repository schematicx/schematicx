-- Each run is one agent's visit to a station: the station it ran at and its number there, 1, 2, … per station on the
-- work item. Runs from before this migration were all their work item's first visit to its station.
ALTER TABLE runs ADD COLUMN station TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN agent_number INTEGER NOT NULL DEFAULT 1;

UPDATE runs SET station = (SELECT work_items.station FROM work_items WHERE work_items.id = runs.work_item_id);
