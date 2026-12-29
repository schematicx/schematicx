-- wait_server is the MCP server an mcp_sign_in wait waits for a sign-in to, '' for every other wait.
ALTER TABLE work_items ADD COLUMN wait_server TEXT NOT NULL DEFAULT '';
