package agentcli_test

import (
	"strings"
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

func TestClaudeArgs_GivesOnlyTheBuiltInToolsTheStationLists(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		tools     []string
		session   string
		wantTools string
		wantTail  []string
	}{
		{
			name:      "station without tools",
			tools:     []string{"Read", "Grep", "Glob", "mcp__schematicx__report", "mcp__schematicx__finish"},
			wantTools: "Read,Grep,Glob",
		},
		{
			name:      "station with Edit, Write and Bash",
			tools:     []string{"Read", "Grep", "Glob", "Edit", "Write", "Bash", "mcp__schematicx__finish", "mcp__db__query"},
			wantTools: "Read,Grep,Glob,Edit,Write,Bash",
		},
		{
			name:      "station with a Bash pattern",
			tools:     []string{"Read", "Grep", "Glob", "Bash(git:*)", "Bash(go test:*)", "mcp__schematicx__finish"},
			wantTools: "Read,Grep,Glob,Bash",
		},
		{
			name:      "resumed session",
			tools:     []string{"Read", "Grep", "Glob", "mcp__schematicx__finish"},
			session:   "s-1",
			wantTools: "Read,Grep,Glob",
			wantTail:  []string{"--resume", "s-1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a station's tools, an MCP config and a model
			tools := tc.tools

			// When building claude's arguments
			got := agentcli.ClaudeArgs(tools, "cfg.json", "opus", tc.session)

			// Then --allowedTools keeps every entry and --tools names only the built-in tools, each once
			want := append([]string{
				"-p", "--output-format", "stream-json", "--verbose",
				"--tools", tc.wantTools, "--allowedTools", strings.Join(tc.tools, ","),
				"--mcp-config", "cfg.json", "--strict-mcp-config", "--model", "opus",
			}, tc.wantTail...)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("ClaudeArgs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestWithoutEnv_LeavesOutOnlyTheNamedVariables(t *testing.T) {
	// Given an environment with GitHub's token variable, an identity's token and an unrelated variable
	env := []string{"GITHUB_TOKEN=a", "ALTAIR_CREDENTIAL=e", "LANG=C"}

	// When leaving out GITHUB_TOKEN and ALTAIR_CREDENTIAL
	got := agentcli.WithoutEnv(env, "GITHUB_TOKEN", "ALTAIR_CREDENTIAL")

	// Then only the unrelated variable is left
	if diff := cmp.Diff([]string{"LANG=C"}, got); diff != "" {
		t.Errorf("env (-want +got):\n%s", diff)
	}
}
