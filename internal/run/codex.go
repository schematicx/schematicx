package run

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// maxCodexStderr is how many characters of the end of codex's stderr a failure reason keeps.
const maxCodexStderr = 2000

// codexArgs is the argv of `codex exec`, reading its prompt from stdin, read-only, with the run's MCP endpoint at mcpURL
// as its one schematicx server whose tool calls may last limit. It resumes thread when that is not "".
func codexArgs(mcpURL string, limit time.Duration, model, thread string) []string {
	server := "mcp_servers." + MCPServerName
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

// withoutEnv is env without the variables names.
func withoutEnv(env []string, names ...string) []string {
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(names, name) {
			kept = append(kept, kv)
		}
	}
	return kept
}

// codexExitReason is how codex exited, with the end of what it printed to stderr.
func codexExitReason(stderr string, waitErr error) string {
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return "codex failed: " + waitErr.Error()
	}
	if exitErr.ExitCode() < 0 {
		return "codex was stopped: " + exitErr.String()
	}
	output := strings.TrimSpace(stderr)
	if runes := []rune(output); len(runes) > maxCodexStderr {
		output = strings.TrimSpace(string(runes[len(runes)-maxCodexStderr:]))
	}
	if output == "" {
		output = "no output"
	}
	return fmt.Sprintf("codex exited with code %d: %s", exitErr.ExitCode(), output)
}
