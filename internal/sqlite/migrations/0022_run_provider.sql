-- provider is the CLI the run's agent ran on and model the model it was given, empty for the CLI's default.
ALTER TABLE runs ADD COLUMN provider TEXT NOT NULL DEFAULT 'claude' CHECK (provider IN ('claude', 'codex'));
ALTER TABLE runs ADD COLUMN model TEXT NOT NULL DEFAULT '';
-- cache_read_tokens is the input read from the provider's cache, kept apart from input_tokens; claude's runs fold it in.
ALTER TABLE runs ADD COLUMN cache_read_tokens INTEGER NOT NULL DEFAULT 0;
