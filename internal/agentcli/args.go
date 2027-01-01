package agentcli

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// ClaudeArgs is the argv of `claude -p`, reading its prompt from stdin, streaming JSON, allowed only tools, with the MCP
// config file at mcpConfig as its only MCP servers, on model unless that is "". It resumes session when that is not "".
// The built-in tools named in tools (those not starting with mcp__, patterns such as Bash(git:*) cut to their name) go
// in --tools as well, so no other built-in tool exists for the agent, whatever the user's Claude Code settings allow.
func ClaudeArgs(tools []string, mcpConfig, model, session string) []string {
	args := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--tools", strings.Join(builtInTools(tools), ","), "--allowedTools", strings.Join(tools, ","),
		"--mcp-config", mcpConfig, "--strict-mcp-config",
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	return args
}

func builtInTools(tools []string) []string {
	var names []string
	for _, tool := range tools {
		if strings.HasPrefix(tool, "mcp__") {
			continue
		}
		name, _, _ := strings.Cut(tool, "(")
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// CodexArgs is the argv of `codex exec`, reading its prompt from stdin, read-only, with the run's MCP endpoint at mcpURL
// as its one schematicx server whose tool calls may last limit. It resumes thread when that is not "".
func CodexArgs(mcpURL string, limit time.Duration, model, thread string) []string {
	server := "mcp_servers." + factory.MCPServerName
	args := []string{
		"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check",
		"-c", `approval_policy="never"`,
		"-c", server + `.url="` + mcpURL + `"`,
		"-c", fmt.Sprintf("%s.tool_timeout_sec=%d", server, int64(math.Ceil(limit.Seconds()))),
		"-c", server + `.default_tools_approval_mode="approve"`,
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if thread != "" {
		args = append(args, "resume", thread)
	}
	return append(args, "-")
}

// WithoutEnv is env without the variables names.
func WithoutEnv(env []string, names ...string) []string {
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(names, name) {
			kept = append(kept, kv)
		}
	}
	return kept
}
