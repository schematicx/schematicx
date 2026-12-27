-- station_prompt is the station prompt the run's agent was given or its resumed session already held, which a later
-- return visit compares with the station's current prompt; NULL while unknown, as for every run from before it.
ALTER TABLE runs ADD COLUMN station_prompt TEXT;
