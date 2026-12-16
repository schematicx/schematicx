-- The SHA-256 hex of the token in the run's MCP endpoint URL; the token itself is never stored. Empty before it is set.
ALTER TABLE runs ADD COLUMN mcp_token_hash TEXT NOT NULL DEFAULT '';

CREATE INDEX runs_mcp_token_hash ON runs (mcp_token_hash);
