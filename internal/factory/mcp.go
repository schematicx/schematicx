package factory

import "strings"

// MCPServer gives the server and tool of a tool written <server>/<tool>, cut at the first slash, and ok false for a
// name without a slash, which is a tool of the factory or of the agent's program.
func (t Tool) MCPServer() (server, tool string, ok bool) {
	server, tool, ok = strings.Cut(t.Name, "/")
	if !ok {
		return "", "", false
	}
	return server, tool, true
}

// IsMCPServerName reports whether name holds only ASCII letters, digits and hyphens. That keeps / out, as it parts the
// server from the tool in a station's tools, and _ too, so __ is free to part them in the names an agent is given.
func IsMCPServerName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}
