package agentcli_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/agentcli"
)

func TestCodexArgs_ResumesTheThreadBeforeTheStdinPrompt(t *testing.T) {
	t.Parallel()

	// Given a run's MCP URL, a 90 second limit, a model and a thread
	url, limit, model, thread := "http://127.0.0.1:4600/mcp/abc", 90*time.Second, "gpt-5-codex", "t-1"

	// When building codex's arguments
	got := agentcli.CodexArgs(url, limit, model, thread)

	// Then the flags come first, then resume and the thread, then - for the prompt on stdin
	want := []string{
		"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check",
		"-c", `approval_policy="never"`,
		"-c", `mcp_servers.schematicx.url="http://127.0.0.1:4600/mcp/abc"`,
		"-c", "mcp_servers.schematicx.tool_timeout_sec=90",
		"-c", `mcp_servers.schematicx.default_tools_approval_mode="approve"`,
		"--model", "gpt-5-codex", "resume", "t-1", "-",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("codexArgs (-want +got):\n%s", diff)
	}
}

func TestWithoutTokens_LeavesOutGitHubsTokenVariablesAndTheNamedOnes(t *testing.T) {
	// Given an environment with GitHub's token variables, an identity's token and an unrelated variable
	env := []string{
		"GITHUB_TOKEN=a", "GH_TOKEN=b", "GITHUB_ENTERPRISE_TOKEN=c", "GH_ENTERPRISE_TOKEN=d", "ALTAIR_CREDENTIAL=e",
		"LANG=C",
	}

	// When leaving out the tokens and ALTAIR_CREDENTIAL
	got := agentcli.WithoutTokens(env, "ALTAIR_CREDENTIAL")

	// Then only the unrelated variable is left
	if diff := cmp.Diff([]string{"LANG=C"}, got); diff != "" {
		t.Errorf("env (-want +got):\n%s", diff)
	}
}
