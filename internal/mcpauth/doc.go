// Package mcpauth signs in to MCP servers that a person signs in to through the browser, following the MCP
// specification's authorization: protected resource metadata (RFC 9728), authorization server metadata (RFC 8414),
// dynamic client registration (RFC 7591) and the authorization code with PKCE S256. It keeps the access it gets in a
// file per server under the home. It belongs to the gateway, the part holding the keys, so it imports nothing from
// this repo and its access never reaches an agent.
package mcpauth
