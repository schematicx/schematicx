package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAddMCPServer_InsertsOnlyTheNewEntryAndKeepsCommentsBlankLinesAndOtherSettings(t *testing.T) {
	// Given a config.yaml with comments above and inside keys, blank lines, quoting and an existing mcp_servers block
	head := `# The factory's home config.
repos:
  # the main clone
  - path: <repo>
    github: 'acme/widgets'

listen: "127.0.0.1:7243"
mcp_servers:
    # error tracking
    sentry:
        url: https://mcp.example.com/sentry  # the hosted server
        token_env: SENTRY_TOKEN
`
	tail := `
# Who may post.
identities:
  reviewer:
    token_env: REVIEWER_TOKEN
max_working: 3
`
	path := writeConfigFile(t, head+tail)

	// When adding a command server
	server := MCPServer{Command: []string{"aws-mcp", "--region", "eu-north-1"}, Env: []string{"AWS_PROFILE"}}
	if err := AddMCPServer(path, "aws", server); err != nil {
		t.Fatalf("add: %v", err)
	}

	// Then the file is the original with only the new entry's lines inserted after the last server, and it loads
	want := head + `    aws:
        command:
            - aws-mcp
            - --region
            - eu-north-1
        env:
            - AWS_PROFILE
` + tail
	if diff := cmp.Diff(want, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	wantServers := map[string]MCPServer{
		"sentry": {URL: "https://mcp.example.com/sentry", TokenEnv: "SENTRY_TOKEN"},
		"aws":    server,
	}
	if diff := cmp.Diff(wantServers, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestAddMCPServer_AddsAnMCPServersBlockAtTheEndWhenTheKeyIsMissing(t *testing.T) {
	// Given a config.yaml with a comment and no mcp_servers, its last line without a line end
	original := "# settings\nrepos: []\nmax_working: 2"
	path := writeConfigFile(t, original)

	// When adding a url server
	server := MCPServer{URL: "https://mcp.example.com/sentry", TokenEnv: "SENTRY_TOKEN"}
	if err := AddMCPServer(path, "sentry", server); err != nil {
		t.Fatalf("add: %v", err)
	}

	// Then an mcp_servers block with the server follows the original text, and Load reads it back
	want := original + "\nmcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry\n    token_env: SENTRY_TOKEN\n"
	if diff := cmp.Diff(want, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(map[string]MCPServer{"sentry": server}, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestAddMCPServer_RefusesAFlowStyleMCPServersAndLeavesTheFile(t *testing.T) {
	// Given a config.yaml whose mcp_servers is written in flow style
	original := "repos: []\nmcp_servers: {sentry: {url: 'https://mcp.example.com/sentry'}}\n"
	path := writeConfigFile(t, original)

	// When adding a server
	err := AddMCPServer(path, "aws", MCPServer{Command: []string{"aws-mcp"}})

	// Then it is refused, naming flow style, and the file is unchanged
	if err == nil || !strings.Contains(err.Error(), "flow style") {
		t.Errorf("add error = %v, want one about flow style", err)
	}
	if diff := cmp.Diff(original, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestAddMCPServer_RefusesAServerTheRulesOfLoadRefuseAndLeavesTheFile(t *testing.T) {
	// Given a config.yaml with no mcp_servers
	original := "repos: []\n"
	path := writeConfigFile(t, original)

	// When adding a url server that sends its token over plain http off loopback
	err := AddMCPServer(path, "sentry", MCPServer{URL: "http://mcp.example.com/sentry", TokenEnv: "SENTRY_TOKEN"})

	// Then it is refused for plain http, and the file is unchanged
	if err == nil || !strings.Contains(err.Error(), "plain http") {
		t.Errorf("add error = %v, want one about plain http", err)
	}
	if diff := cmp.Diff(original, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestRemoveMCPServer_TakesOutOnlyTheEntryAndKeepsCommentsAndOtherSettings(t *testing.T) {
	// Given a config.yaml with three servers, the middle one aws with a comment above it, and settings after them
	head := "# The factory's home config.\nrepos: []\nmcp_servers:\n  # error tracking\n  sentry:\n" +
		"    url: https://mcp.example.com/sentry  # hosted\n    token_env: SENTRY_TOKEN\n\n"
	entry := "  # cloud\n  aws:\n    command: [aws-mcp, --region, eu-north-1]\n    env:\n      - AWS_PROFILE\n"
	tail := "  # paging\n  pager:\n    url: https://mcp.example.com/pager\n\n# Agents at once.\nmax_working: 3\n"
	path := writeConfigFile(t, head+entry+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the file is the original without aws's lines, and Load reads the other two servers
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]MCPServer{
		"sentry": {URL: "https://mcp.example.com/sentry", TokenEnv: "SENTRY_TOKEN"},
		"pager":  {URL: "https://mcp.example.com/pager"},
	}
	if diff := cmp.Diff(want, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsAFileCommentAboveTheServerAtAnotherIndentation(t *testing.T) {
	// Given a config.yaml whose server aws has a comment at the file's own indentation right above it
	head := "mcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry\n# Keep this file readable by the owner only.\n"
	path := writeConfigFile(t, head+"  aws:\n    command: [aws-mcp]\n")

	// When removing aws
	if err := RemoveMCPServer(path, "aws"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the file comment stays
	if diff := cmp.Diff(head, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_LeavesAnEmptyMCPServersThatLoadsWhenTheLastServerGoes(t *testing.T) {
	// Given a config.yaml whose only server is sentry, followed by another setting
	head := "repos: []\nmcp_servers:\n"
	tail := "\n# Agents at once.\nmax_working: 3\n"
	path := writeConfigFile(t, head+"  sentry:\n    url: https://mcp.example.com/sentry\n"+tail)

	// When removing sentry
	if err := RemoveMCPServer(path, "sentry"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then mcp_servers stays, empty, the rest is unchanged, and Load reads no server
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.MCPServers) != 0 {
		t.Errorf("mcp_servers = %v, want none", cfg.MCPServers)
	}
}

func TestRemoveMCPServer_RefusesAServerTheFileLacksAndLeavesTheFile(t *testing.T) {
	// Given a config.yaml with only sentry
	original := "repos: []\nmcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry\n"
	path := writeConfigFile(t, original)

	// When removing aws
	err := RemoveMCPServer(path, "aws")

	// Then it is refused, naming aws, and the file is unchanged
	if err == nil || !strings.Contains(err.Error(), "has no aws") {
		t.Errorf("remove error = %v, want one saying mcp_servers has no aws", err)
	}
	if diff := cmp.Diff(original, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestRemoveMCPServer_RefusesAFlowStyleMCPServersAndLeavesTheFile(t *testing.T) {
	// Given a config.yaml whose mcp_servers is written in flow style
	original := "repos: []\nmcp_servers: {sentry: {url: 'https://mcp.example.com/sentry'}}\n"
	path := writeConfigFile(t, original)

	// When removing sentry
	err := RemoveMCPServer(path, "sentry")

	// Then it is refused, naming flow style, and the file is unchanged
	if err == nil || !strings.Contains(err.Error(), "flow style") {
		t.Errorf("remove error = %v, want one about flow style", err)
	}
	if diff := cmp.Diff(original, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}
