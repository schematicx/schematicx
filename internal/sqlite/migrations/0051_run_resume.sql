-- What a running run's turns keep only in memory, so a restarted engine can go on with a run whose runner still holds
-- its turn's job: the end of its time limit as UTC RFC 3339 text ('' while it waits for its clone outside the limit),
-- whether its agent was reminded to call finish, the fresh session's prompt it falls back to when claude cannot
-- resume its session ('' for none), and the branch its gateway grant names. The turn's provider, model and time limit
-- are in its job's request.
ALTER TABLE runs ADD COLUMN deadline TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN reminded INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN fallback_prompt TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN grant_branch TEXT NOT NULL DEFAULT '';
