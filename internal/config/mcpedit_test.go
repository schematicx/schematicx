package config

import (
	"fmt"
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

func TestAddMCPServer_LeavesADeeperCommentAtTheEndOfTheLastServerWithIt(t *testing.T) {
	// Given a config.yaml whose last server ends with a comment indented as its settings, then a blank line and a key
	head := "mcp_servers:\n  aws:\n    command: [aws-mcp]\n    # env: [OLD_PROFILE]\n"
	tail := "\nmax_working: 2\n"
	path := writeConfigFile(t, head+tail)

	// When adding sentry
	if err := AddMCPServer(path, "sentry", MCPServer{URL: "https://mcp.example.com"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	// Then sentry comes after that comment
	want := head + "  sentry:\n    url: https://mcp.example.com\n" + tail
	if diff := cmp.Diff(want, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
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
		"    url: https://mcp.example.com/sentry  # hosted\n    token_env: SENTRY_TOKEN\n\n  # cloud\n"
	entry := "  aws:\n    command: [aws-mcp, --region, eu-north-1]\n    env:\n      - AWS_PROFILE\n"
	tail := "  # paging\n  pager:\n    url: https://mcp.example.com/pager\n\n# Agents at once.\nmax_working: 3\n"
	path := writeConfigFile(t, head+entry+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the file is the original without aws's lines, its comment kept, and Load reads the other two servers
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
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the file comment stays
	if diff := cmp.Diff(head, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsTheCommentsBetweenMCPServersAndItsFirstServer(t *testing.T) {
	// Given a config.yaml whose mcp_servers opens with a comment and a commented-out server above its first server aws
	head := "mcp_servers:\n  # keep sorted\n  # old:\n  #   url: https://mcp.example.com/old\n"
	tail := "  sentry:\n    url: https://mcp.example.com/sentry\n"
	path := writeConfigFile(t, head+"  aws:\n    command: [aws-mcp]\n"+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then both comments stay
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_TakesOutTheEntrysOwnCommentsAndKeepsEveryByteAroundIt(t *testing.T) {
	// Given a config.yaml whose server aws holds a comment line and inline comments on a flow list over three lines,
	// with comment and blank lines above its key and after its last setting
	head := "# The factory's home config.\nmcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry # hosted\n" +
		"\n  # cloud, kept sorted\n# file note\n"
	entry := "  aws:\n    # staging profiles only\n    command: [aws-mcp, # first\n      --verbose, # second\n" +
		"      --debug] # third\n    env: [AWS_PROFILE]  # ops\n"
	tail := "    # trailing note\n\n  # paging\n  pager:\n    url: https://mcp.example.com/pager\n\nmax_working: 3 # at once\n"
	path := writeConfigFile(t, head+entry+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the file is the original without the entry's lines, its comments included, and every other byte the same
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsNoDataLineOfABlockScalarThatLooksLikeAComment(t *testing.T) {
	// Given a config.yaml whose server aws has a block scalar with a line starting with #
	path := writeConfigFile(t, "mcp_servers:\n  aws:\n    command:\n      - aws-mcp\n      - |\n        # not a comment\n"+
		"  sentry:\n    url: https://mcp.example.com/sentry\n")

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the whole entry goes
	want := "mcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry\n"
	if diff := cmp.Diff(want, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsTheFooterAndEndMarkerOfTheDocument(t *testing.T) {
	// Given a config.yaml whose last server aws is followed by a comment and the document's end marker
	head := "mcp_servers:\n"
	tail := "\n# Keep this file under version control\n...\n"
	path := writeConfigFile(t, head+"  aws:\n    command: [aws-mcp]\n"+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the blank line, the comment and the end marker stay byte for byte
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsTheDocumentsAfterTheFirst(t *testing.T) {
	// Given a config.yaml whose last server aws ends the first of two documents
	head := "mcp_servers:\n"
	tail := "---\nnote: x\n"
	path := writeConfigFile(t, head+"  aws:\n    command: [aws-mcp]\n"+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the second document stays byte for byte
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_KeepsTheFooterOfAFileWithARepoPathThatReadsAsNaN(t *testing.T) {
	// Given a config.yaml with the repo path .nan, which reads as NaN when its type is not known, and a footer comment
	head := "repos:\n  - path: .nan\n    github: acme/widgets\nmcp_servers:\n"
	tail := "# Keep this file under version control\n"
	path := writeConfigFile(t, head+"  aws:\n    command: [aws-mcp]\n"+tail)

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the footer comment stays byte for byte
	if diff := cmp.Diff(head+tail, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_TakesOutABlockScalarLineWithTheTextOfAComment(t *testing.T) {
	// Given a config.yaml with a comment "# todo" and a server aws whose block scalar ends in the line "# todo"
	path := writeConfigFile(t, "# todo\nmcp_servers:\n  aws:\n    command:\n      - aws-mcp\n      - |\n        # todo\n")

	// When removing aws
	if err := RemoveMCPServer(path, "aws", func() error { return nil }); err != nil {
		t.Fatalf("remove: %v", err)
	}

	// Then the block scalar's line goes with the entry and the comment stays
	if diff := cmp.Diff("# todo\nmcp_servers:\n", readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
}

func TestRemoveMCPServer_LeavesAnEmptyMCPServersThatLoadsWhenTheLastServerGoes(t *testing.T) {
	// Given a config.yaml whose only server is sentry, followed by another setting
	head := "repos: []\nmcp_servers:\n"
	tail := "\n# Agents at once.\nmax_working: 3\n"
	path := writeConfigFile(t, head+"  sentry:\n    url: https://mcp.example.com/sentry\n"+tail)

	// When removing sentry
	if err := RemoveMCPServer(path, "sentry", func() error { return nil }); err != nil {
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
	err := RemoveMCPServer(path, "aws", func() error { return nil })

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
	err := RemoveMCPServer(path, "sentry", func() error { return nil })

	// Then it is refused, naming flow style, and the file is unchanged
	if err == nil || !strings.Contains(err.Error(), "flow style") {
		t.Errorf("remove error = %v, want one about flow style", err)
	}
	if diff := cmp.Diff(original, readFile(t, path)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestAddMCPServer_KeepsEveryServerOfAddsRunAtOnce(t *testing.T) {
	// Given a config.yaml without servers
	path := writeConfigFile(t, "max_working: 2\n")

	// When twenty servers are added at once
	const n = 20
	errs := make(chan error, n)
	for i := range n {
		go func() {
			errs <- AddMCPServer(path, fmt.Sprintf("s%d", i), MCPServer{URL: "https://mcp.example.com"})
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Errorf("add: %v", err)
		}
	}

	// Then the file holds all twenty
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != n {
		t.Errorf("servers = %d, want %d", len(cfg.MCPServers), n)
	}
}

func TestAddMCPServer_WritesThroughALinkAndKeepsTheFilesPermissions(t *testing.T) {
	// Given config.yaml as a link to a file others may read
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(target, []byte("max_working: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	// When a server is added through the link
	if err := AddMCPServer(link, "sentry", MCPServer{URL: "https://mcp.example.com"}); err != nil {
		t.Fatal(err)
	}

	// Then the link still leads to the file, which holds the server and keeps its permissions
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.yaml is no longer a link: %v", err)
	}
	if !strings.Contains(readFile(t, target), "sentry:") {
		t.Errorf("the link's target %q lacks sentry", readFile(t, target))
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %v (%v), want 0644", info.Mode().Perm(), err)
	}
}
