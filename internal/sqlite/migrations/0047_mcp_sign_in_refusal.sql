-- refusal is the OAuth error code the browser brought back in place of a code, such as access_denied, NULL until then.
ALTER TABLE mcp_sign_ins ADD COLUMN refusal TEXT;
