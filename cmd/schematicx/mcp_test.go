package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
	"github.com/schematicx/schematicx/internal/porttest"
)

// fakeMCPProgramArg as the only argument makes the test binary an MCP server on stdin and stdout.
const fakeMCPProgramArg = "fake-mcp-program"

var fakeTools = []string{"search_issues", "get_event"}

const fakeToken = "fake-sentry-token"

// fakeMCPAnswer is the JSON-RPC result for method, and false for a method the fake does not know.
func fakeMCPAnswer(method string) (any, bool) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
			"serverInfo": map[string]any{"name": "fake", "version": "1"},
		}, true
	case "tools/list":
		tools := []map[string]any{}
		for _, name := range fakeTools {
			tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
		}
		return map[string]any{"tools": tools}, true
	}
	return nil, false
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func fakeMCPReply(req rpcRequest) map[string]any {
	result, ok := fakeMCPAnswer(req.Method)
	if !ok {
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "no"}}
	}
	return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
}

func runFakeMCPProgram() {
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var req rpcRequest
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		if encoder.Encode(fakeMCPReply(req)) != nil {
			return
		}
	}
}

// startFakeMCPServer serves the fake MCP server over HTTP, answering only requests bearing fakeToken.
func startFakeMCPServer(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fakeToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(fakeMCPReply(req))
	}))
	t.Cleanup(ts.Close)
	return ts.URL + "/mcp"
}

const mcpHomeConfig = `# The home's settings.
repos: []

# Agents at once.
max_working: 2
`

func mcpHome(t *testing.T, content string) (home, configPath string) {
	t.Helper()
	home = t.TempDir()
	configPath = filepath.Join(home, "config.yaml")
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, configPath
}

func readBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMCPAdd_AddsAURLServerAndPrintsItsTools(t *testing.T) {
	// Given a home, a fake MCP server reached by URL and its token in SENTRY_TOKEN
	home, configPath := mcpHome(t, mcpHomeConfig)
	url := startFakeMCPServer(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)

	// When adding it as sentry
	code, stdout, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", url, "--token-env", "SENTRY_TOKEN")

	// Then it exits 0, prints the server's tools one per line, and config.yaml holds sentry with that url and token_env
	if code != 0 {
		t.Fatalf("mcp add = %d, stderr %q; want 0", code, stderr)
	}
	if diff := cmp.Diff(strings.Join(fakeTools, "\n")+"\n", stdout); diff != "" {
		t.Errorf("stdout (-want +got):\n%s", diff)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]config.MCPServer{"sentry": {URL: url, TokenEnv: "SENTRY_TOKEN"}}
	if diff := cmp.Diff(want, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestMCPAdd_AddsAServerThatNeedsASignInAndTellsToConnect(t *testing.T) {
	// Given a home and notes, a server at a url that answers 401 until it is signed in to
	home, configPath := mcpHome(t, mcpHomeConfig)
	oauth := mcpauthtest.New(t, mcpauthtest.Options{})

	// When adding it without --token-env
	code, _, stderr := runCommand("mcp", "add", "notes", "--home", home, "--url", oauth.MCPURL)

	// Then it exits 0 telling to run mcp connect, and config.yaml holds notes with its url
	if code != 0 || !strings.Contains(stderr, "run schematicx mcp connect notes") {
		t.Fatalf("mcp add = %d, stderr %q; want 0 telling to run mcp connect notes", code, stderr)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(map[string]config.MCPServer{"notes": {URL: oauth.MCPURL}}, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestMCPAdd_TellsThatTheRunningEngineReadsTheVariablesFromItsOwnEnvironment(t *testing.T) {
	// Given a home, a fake MCP server reached by URL and its token in SENTRY_TOKEN
	home, _ := mcpHome(t, mcpHomeConfig)
	url := startFakeMCPServer(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)

	// When adding it as sentry
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", url, "--token-env", "SENTRY_TOKEN")

	// Then it exits 0, and stderr names SENTRY_TOKEN as read from the engine's environment, needing a restart when new
	if code != 0 {
		t.Fatalf("mcp add = %d, stderr %q; want 0", code, stderr)
	}
	if !strings.Contains(stderr, "SENTRY_TOKEN") || !strings.Contains(stderr, "restart") {
		t.Errorf("stderr %q, want a note that a running engine needs SENTRY_TOKEN set when it started", stderr)
	}
}

func TestMCPAdd_TellsThatAProgramStartsWithoutAVariableTheRunningEngineLacks(t *testing.T) {
	// Given a home and AWS_PROFILE set
	home, _ := mcpHome(t, mcpHomeConfig)
	t.Setenv("AWS_PROFILE", "dev")

	// When adding the fake MCP program as aws, given AWS_PROFILE
	code, _, stderr := runCommand("mcp", "add", "aws", "--home", home, "--env", "AWS_PROFILE", "--",
		os.Args[0], fakeMCPProgramArg)

	// Then it exits 0, and stderr says the program starts without AWS_PROFILE when the engine lacks it, not that runs fail
	if code != 0 {
		t.Fatalf("mcp add = %d, stderr %q; want 0", code, stderr)
	}
	if !strings.Contains(stderr, "AWS_PROFILE") || !strings.Contains(stderr, "starts without") ||
		strings.Contains(stderr, "fails") {
		t.Errorf("stderr %q, want a note that the program starts without AWS_PROFILE if the engine lacks it", stderr)
	}
}

func TestMCPAdd_TellsThatAProgramStartsWithoutAProxyVariableTheRunningEngineLacks(t *testing.T) {
	// Given a home and HTTPS_PROXY set
	home, _ := mcpHome(t, mcpHomeConfig)
	t.Setenv("HTTPS_PROXY", "http://proxy.example.com:3128")

	// When adding the fake MCP program as aws, given only HTTPS_PROXY
	code, _, stderr := runCommand("mcp", "add", "aws", "--home", home, "--env", "HTTPS_PROXY", "--",
		os.Args[0], fakeMCPProgramArg)

	// Then it exits 0, and stderr says the program starts without HTTPS_PROXY when the engine lacks it
	if code != 0 {
		t.Fatalf("mcp add = %d, stderr %q; want 0", code, stderr)
	}
	if !strings.Contains(stderr, "HTTPS_PROXY") || !strings.Contains(stderr, "starts without") {
		t.Errorf("stderr %q, want a note that the program starts without HTTPS_PROXY if the engine lacks it", stderr)
	}
}

func TestMCPAdd_AddsAProgramServerWithItsEnv(t *testing.T) {
	// Given a home and AWS_PROFILE set
	home, configPath := mcpHome(t, mcpHomeConfig)
	t.Setenv("AWS_PROFILE", "dev")

	// When adding the fake MCP program as aws, given AWS_PROFILE
	code, stdout, stderr := runCommand("mcp", "add", "aws", "--home", home, "--env", "AWS_PROFILE", "--",
		os.Args[0], fakeMCPProgramArg)

	// Then it exits 0, prints the tools, and config.yaml holds aws as that command with env [AWS_PROFILE]
	if code != 0 {
		t.Fatalf("mcp add = %d, stderr %q; want 0", code, stderr)
	}
	if diff := cmp.Diff(strings.Join(fakeTools, "\n")+"\n", stdout); diff != "" {
		t.Errorf("stdout (-want +got):\n%s", diff)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := map[string]config.MCPServer{
		"aws": {Command: []string{os.Args[0], fakeMCPProgramArg}, Env: []string{"AWS_PROFILE"}},
	}
	if diff := cmp.Diff(want, cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestMCPAdd_RefusesAServerThatDoesNotAnswerAndLeavesTheConfig(t *testing.T) {
	// Given a home and a url where nothing answers any more
	home, configPath := mcpHome(t, mcpHomeConfig)
	url := "http://" + porttest.Reserve(t).Addr() + "/mcp"

	// When adding it
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", url)

	// Then it exits 1, says it could not connect, and config.yaml's bytes are unchanged
	if code != 1 {
		t.Errorf("mcp add = %d, want 1", code)
	}
	if !strings.Contains(stderr, "could not connect") {
		t.Errorf("stderr %q does not say it could not connect", stderr)
	}
	if diff := cmp.Diff(mcpHomeConfig, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPAdd_RefusesAURLWithAHashPartBeforeConnecting(t *testing.T) {
	// Given a home and a server counting its requests
	home, configPath := mcpHome(t, mcpHomeConfig)
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(ts.Close)

	// When adding it with a url that has a # part
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", ts.URL+"/x#y")

	// Then it exits 1 saying the url has a # part, the server got no request, and config.yaml is unchanged
	if code != 1 {
		t.Errorf("mcp add = %d, want 1", code)
	}
	if !strings.Contains(stderr, "url has a # part") {
		t.Errorf("stderr %q does not say the url has a # part", stderr)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("server got %d requests, want none", n)
	}
	if diff := cmp.Diff(mcpHomeConfig, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPAdd_RefusesATakenNameAndLeavesTheConfig(t *testing.T) {
	// Given a home whose mcp_servers already has sentry, and a fake server that answers
	original := mcpHomeConfig + "mcp_servers:\n  sentry:\n    url: https://mcp.example.com/sentry\n"
	home, configPath := mcpHome(t, original)
	url := startFakeMCPServer(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)

	// When adding another server as sentry
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", url, "--token-env", "SENTRY_TOKEN")

	// Then it exits 1, says the name is taken, and config.yaml's bytes are unchanged
	if code != 1 {
		t.Errorf("mcp add = %d, want 1", code)
	}
	if !strings.Contains(stderr, "taken") {
		t.Errorf("stderr %q does not say the name is taken", stderr)
	}
	if diff := cmp.Diff(original, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPAdd_RefusesAValuePastedWhereAVariableNameBelongsWithoutRepeatingIt(t *testing.T) {
	url := startFakeMCPServer(t)
	for _, tt := range []struct {
		name  string
		args  []string
		value string
		flag  string
	}{
		{"TokenInTokenEnv", []string{"--url", url, "--token-env", "ghp_abcdefghijklmnop1234"}, "ghp_abcdefghijklmnop1234", "--token-env"},
		{"KeyInSecondEnv", []string{"--env", "AWS_PROFILE", "--env", "sk-ant-xyz", "--", os.Args[0], fakeMCPProgramArg}, "sk-ant-xyz", "the 2nd --env"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a home and a value pasted where a variable's name belongs
			home, configPath := mcpHome(t, mcpHomeConfig)
			t.Setenv("AWS_PROFILE", "dev")

			// When adding the server
			code, stdout, stderr := runCommand(append([]string{"mcp", "add", "pasted", "--home", home}, tt.args...)...)

			// Then it exits 1 naming the flag, no part of the value is in stdout or stderr, and config.yaml is unchanged
			if code != 1 {
				t.Errorf("mcp add = %d, want 1", code)
			}
			if !strings.Contains(stderr, tt.flag+" is not the name") {
				t.Errorf("stderr %q does not name %s", stderr, tt.flag)
			}
			for _, part := range []string{tt.value, tt.value[:6], tt.value[len(tt.value)-4:]} {
				if strings.Contains(stdout, part) || strings.Contains(stderr, part) {
					t.Errorf("output holds %q: stdout %q, stderr %q", part, stdout, stderr)
				}
			}
			if diff := cmp.Diff(mcpHomeConfig, readBytes(t, configPath)); diff != "" {
				t.Errorf("config.yaml (-before +after):\n%s", diff)
			}
		})
	}
}

func TestMCPAdd_RefusesAGitHubTokenVariableWithoutTellingWhetherItIsSet(t *testing.T) {
	url := startFakeMCPServer(t)
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"MainTokenInEnv", []string{"--env", "GH_TOKEN", "--", os.Args[0], fakeMCPProgramArg}},
		{"IdentityTokenInTokenEnv", []string{"--url", url, "--token-env", "ALTAIR_GITHUB_TOKEN"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a home with the identity altair, and neither GH_TOKEN nor altair's token variable set
			content := mcpHomeConfig + "identities:\n  altair:\n    token_env: ALTAIR_GITHUB_TOKEN\n"
			home, configPath := mcpHome(t, content)
			for _, name := range []string{"GH_TOKEN", "ALTAIR_GITHUB_TOKEN"} {
				t.Setenv(name, "")
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}

			// When adding a server naming one of them
			code, _, stderr := runCommand(append([]string{"mcp", "add", "gh", "--home", home}, tt.args...)...)

			// Then it exits 1 saying the variable holds a GitHub token, not whether it is set, and config.yaml is unchanged
			if code != 1 {
				t.Errorf("mcp add = %d, want 1", code)
			}
			if !strings.Contains(stderr, "GitHub token") || strings.Contains(stderr, " set ") {
				t.Errorf("stderr %q, want a GitHub token refusal that does not say whether it is set", stderr)
			}
			if diff := cmp.Diff(content, readBytes(t, configPath)); diff != "" {
				t.Errorf("config.yaml (-before +after):\n%s", diff)
			}
		})
	}
}

func TestMCPAdd_RefusesAnEmptyTokenEnv(t *testing.T) {
	// Given a home and a fake MCP server reached by URL
	home, configPath := mcpHome(t, mcpHomeConfig)
	url := startFakeMCPServer(t)

	// When adding it with --token-env given as empty, as an unset shell variable expands
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", url, "--token-env", "")

	// Then it exits 1 naming --token-env, and config.yaml is unchanged
	if code != 1 {
		t.Errorf("mcp add = %d, want 1", code)
	}
	if !strings.Contains(stderr, "--token-env") {
		t.Errorf("stderr %q does not name --token-env", stderr)
	}
	if diff := cmp.Diff(mcpHomeConfig, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPAdd_TellsToRunInitWhenTheHomeHasNoConfig(t *testing.T) {
	// Given an empty home
	home := t.TempDir()

	// When adding a server
	code, _, stderr := runCommand("mcp", "add", "sentry", "--home", home, "--url", "https://mcp.example.com/sentry")

	// Then it exits 1 and tells to run init first
	if code != 1 || !strings.Contains(stderr, "run `schematicx init` first") {
		t.Errorf("mcp add = %d, stderr %q; want 1 telling to run init first", code, stderr)
	}
}

func TestMCPAdd_ExitsTwoWithoutAName(t *testing.T) {
	// Given no name before the flags
	// When running mcp add
	code, _, _ := runCommand("mcp", "add", "--url", "https://mcp.example.com/sentry")

	// Then it is a usage error
	if code != 2 {
		t.Errorf("mcp add = %d, want 2", code)
	}
}

func TestMCPAdd_RefusesTheVariableOfTheJiraAccess(t *testing.T) {
	// Given a home whose jira block reads its access from ACME_JIRA, which is set, and a server that would answer
	url := startFakeMCPServer(t)
	content := "repos:\n  - { path: widgets, github: acme/widgets }\njira:\n  site: https://acme.atlassian.net\n" +
		"  token_env: ACME_JIRA\n  projects:\n    - { key: ABC, repo: acme/widgets }\n"
	home, _ := mcpHome(t, content)
	t.Setenv("ACME_JIRA", "value")

	// When adding the server with ACME_JIRA as its token
	code, _, stderr := runCommand("mcp", "add", "docs", "--home", home, "--url", url, "--token-env", "ACME_JIRA")

	// Then it is refused as a variable only the gateway reads
	if code != 1 || !strings.Contains(stderr, "only the gateway reads") {
		t.Errorf("mcp add = %d, stderr %q, want 1 and a refusal", code, stderr)
	}
}
