-- The prompt a queued run resumes its agent's claude session with, its session_id, when a person_reply wait at an
-- agent station is answered; empty for a run that starts fresh.
ALTER TABLE runs ADD COLUMN resume_prompt TEXT NOT NULL DEFAULT '';
