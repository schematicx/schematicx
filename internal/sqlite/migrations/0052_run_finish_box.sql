-- What a running run's agent handed in or ran into before its turn ended, kept as it happens so a restarted engine ends
-- the run the same way: the finish, in the finish_* columns of 0009 with its reviewed head, its hold ('' for none) and
-- where its move takes the work item as JSON text ('' when none was judged); the failure finish gave the run ('' for
-- none); how many finish calls were refused for their outcome; and the MCP server whose sign-in holds the run ('' for
-- none) with the prompt its session resumes with. That the agent asked or waits on its spawns is in status, question
-- and waits_on_spawns.
ALTER TABLE runs ADD COLUMN finish_reviewed_head TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_hold_for TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_arrival TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finish_failure TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN outcome_refusals INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN sign_in_server TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN sign_in_resume TEXT NOT NULL DEFAULT '';
