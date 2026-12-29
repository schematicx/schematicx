-- mcp_sign_ins are the sign-ins to MCP servers that `schematicx mcp connect` waits on, by the SHA-256 of their state.
-- code is what the browser brought back, NULL until it comes. The verifier that makes a code usable is never here.
CREATE TABLE mcp_sign_ins (
    state_sha256 TEXT PRIMARY KEY,
    server TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    code TEXT
);
