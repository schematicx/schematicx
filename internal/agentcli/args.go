package agentcli

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
)

// ClaudeArgs is the argv of `claude -p` with prompt, streaming JSON, allowed only tools, with the MCP config file at
// mcpConfig as its only MCP servers, on model unless that is "". It resumes session when that is not "".
func ClaudeArgs(prompt string, tools []string, mcpConfig, model, session string) []string {
	args := []string{
		"-p", prompt, "--output-format", "stream-json", "--verbose", "--allowedTools", strings.Join(tools, ","),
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

// gitHubTokenEnvs are the variables GitHub's tools read the main token from.
var gitHubTokenEnvs = []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN"}

// WithoutTokens is env without the variables GitHub's tools read the main token from and without the variables names.
func WithoutTokens(env []string, names ...string) []string {
	hidden := slices.Concat(gitHubTokenEnvs, names)
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(hidden, name) {
			kept = append(kept, kv)
		}
	}
	return kept
}
