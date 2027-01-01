package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
	"github.com/schematicx/schematicx/internal/porttest"
)

// mcpDefinition writes a definition with factory ops whose station build lists tools, and gives its folder.
func mcpDefinition(t *testing.T, tools string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"factories/ops/factory.yaml":      "name: Ops\nletter: O\ncolor: red\n",
		"factories/ops/stations/build.md": "---\nstarts_on: { label: ready }\ntools: [" + tools + "]\nnext: end\n---\nB.\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func silentURL(t *testing.T) string {
	t.Helper()
	url := "http://" + porttest.Reserve(t).Addr() + "/mcp"
	return url
}

func TestMCPList_PrintsEachServerWithWhetherItAnswersAndTheStationsUsingIt(t *testing.T) {
	// Given a fake server sentry that answers, a url pager where nothing answers, and station build using sentry
	sentry := startFakeMCPServer(t)
	pager := silentURL(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)
	def := mcpDefinition(t, "read_pr, sentry/*")
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  sentry:\n    url: %s\n    token_env: SENTRY_TOKEN\n"+
		"  pager:\n    url: %s\n", def, sentry, pager))

	// When listing the servers
	code, stdout, stderr := runCommand("mcp", "list", "--home", home)

	// Then it exits 0 and prints pager, not answering and used by no station, then sentry, answering, used by ops/build
	if code != 0 {
		t.Fatalf("mcp list = %d, stderr %q; want 0", code, stderr)
	}
	pagerPart, sentryPart, found := strings.Cut(stdout, "sentry: url "+sentry+"\n")
	if !found {
		t.Fatalf("stdout %q has no line for sentry after pager", stdout)
	}
	if !strings.HasPrefix(pagerPart, "pager: url "+pager+"\n  answers: no: ") ||
		!strings.HasSuffix(pagerPart, "\n  stations: no station\n") {
		t.Errorf("pager's lines = %q, want it not answering and used by no station", pagerPart)
	}
	want := "  answers: yes, 2 tools\n  stations: ops/build\n"
	if diff := cmp.Diff(want, sentryPart); diff != "" {
		t.Errorf("sentry's lines (-want +got):\n%s", diff)
	}
}

func TestMCPList_ListsTheServersWhenTheDefinitionDoesNotRead(t *testing.T) {
	// Given a fake server sentry that answers and a definition folder that does not exist
	sentry := startFakeMCPServer(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  sentry:\n    url: %s\n    token_env: SENTRY_TOKEN\n",
		filepath.Join(t.TempDir(), "missing"), sentry))

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", home)

	// Then sentry is listed as answering, and its stations as not readable
	want := "sentry: url " + sentry + "\n  answers: yes, 2 tools\n  stations: the definition could not be read\n"
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if diff := cmp.Diff(want, stdout); diff != "" {
		t.Errorf("stdout (-want +got):\n%s", diff)
	}
}

func TestMCPList_ShowsAProgramServerByItsProgramAndArguments(t *testing.T) {
	// Given a program server aws whose program ends at once
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  aws:\n    command: ['false', --region, eu]\n",
		mcpDefinition(t, "aws/describe")))

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", home)

	// Then aws is shown by its program and arguments, not answering, used by ops/build
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if !strings.HasPrefix(stdout, "aws: program false --region eu\n  answers: no: ") ||
		!strings.HasSuffix(stdout, "\n  stations: ops/build\n") {
		t.Errorf("stdout = %q, want aws by its program, not answering, used by ops/build", stdout)
	}
}

const mcpRemoveServers = "mcp_servers:\n  # cloud\n  aws:\n    url: https://mcp.example.com/aws\n" +
	"  sentry:\n    url: https://mcp.example.com/sentry\n"

func TestMCPRemove_RemovesAServerNoStationUsesAndKeepsTheRest(t *testing.T) {
	// Given a home with aws and sentry, whose station build uses only sentry
	head := fmt.Sprintf("# The home's settings.\ndefinition: %q\n", mcpDefinition(t, "sentry/*"))
	tail := "\n# Agents at once.\nmax_working: 2\n"
	home, configPath := mcpHome(t, head+mcpRemoveServers+tail)

	// When removing aws
	code, _, stderr := runCommand("mcp", "remove", "aws", "--home", home)

	// Then it exits 0, the file is the original without aws's lines, its comment kept, and Load reads only sentry
	if code != 0 {
		t.Fatalf("mcp remove = %d, stderr %q; want 0", code, stderr)
	}
	want := head + "mcp_servers:\n  # cloud\n  sentry:\n    url: https://mcp.example.com/sentry\n" + tail
	if diff := cmp.Diff(want, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-want +got):\n%s", diff)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if diff := cmp.Diff(map[string]config.MCPServer{"sentry": {URL: "https://mcp.example.com/sentry"}},
		cfg.MCPServers); diff != "" {
		t.Errorf("mcp_servers (-want +got):\n%s", diff)
	}
}

func TestMCPRemove_RefusesAServerAStationUsesAndLeavesTheConfig(t *testing.T) {
	// Given a home with aws, whose station build lists aws/describe
	original := fmt.Sprintf("definition: %q\n", mcpDefinition(t, "aws/describe")) + mcpRemoveServers
	home, configPath := mcpHome(t, original)

	// When removing aws
	code, _, stderr := runCommand("mcp", "remove", "aws", "--home", home)

	// Then it exits 1 naming build, and config.yaml's bytes are unchanged
	if code != 1 {
		t.Errorf("mcp remove = %d, want 1", code)
	}
	if !strings.Contains(stderr, "ops/build") {
		t.Errorf("stderr %q does not name station build", stderr)
	}
	if diff := cmp.Diff(original, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPRemove_RefusesWhenTheDefinitionDoesNotReadAndLeavesTheConfig(t *testing.T) {
	// Given a home with aws and a definition folder that does not exist
	original := fmt.Sprintf("definition: %q\n", filepath.Join(t.TempDir(), "missing")) + mcpRemoveServers
	home, configPath := mcpHome(t, original)

	// When removing aws
	code, _, stderr := runCommand("mcp", "remove", "aws", "--home", home)

	// Then it exits 1 saying the definition could not be read, and config.yaml's bytes are unchanged
	if code != 1 || !strings.Contains(stderr, "could not read the definition") {
		t.Errorf("mcp remove = %d, stderr %q; want 1 saying the definition could not be read", code, stderr)
	}
	if diff := cmp.Diff(original, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPRemove_RefusesANameConfigLacks(t *testing.T) {
	// Given a home with aws and sentry
	original := fmt.Sprintf("definition: %q\n", mcpDefinition(t, "read_pr")) + mcpRemoveServers
	home, configPath := mcpHome(t, original)

	// When removing pager
	code, _, stderr := runCommand("mcp", "remove", "pager", "--home", home)

	// Then it exits 1 saying config.yaml has no pager, and config.yaml's bytes are unchanged
	if code != 1 || !strings.Contains(stderr, "has no server pager") {
		t.Errorf("mcp remove = %d, stderr %q; want 1 saying there is no server pager", code, stderr)
	}
	if diff := cmp.Diff(original, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPList_SaysANeverSignedInServerNeedsASignIn(t *testing.T) {
	// Given notes, a server at a url without token_env that needs a sign-in, never signed in to
	oauth := mcpauthtest.New(t, mcpauthtest.Options{})
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  notes:\n    url: %s\n",
		mcpDefinition(t, "notes/search"), oauth.MCPURL))

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", home)

	// Then notes is not answering and needs a sign-in with mcp connect
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if !strings.HasPrefix(stdout, "notes: url "+oauth.MCPURL+"\n  answers: no: ") ||
		!strings.Contains(stdout, "\n  sign-in: needed; run schematicx mcp connect notes\n") {
		t.Errorf("stdout = %q, want notes not answering and needing a sign-in", stdout)
	}
}

// connectNotes signs in to notes of f's home with mcp connect.
func connectNotes(t *testing.T, f connectFixture) {
	t.Helper()
	fastSignIn(t, time.Minute)
	c := startConnect(t, f.home)
	httpGet(t, f.oauth.Approve(t, c.authorizeURL(t)))
	if code := c.wait(t); code != 0 {
		t.Fatalf("connect = %d, stderr %q", code, c.stderr.String())
	}
}

func TestMCPList_SaysAServerSignedInToWithConnectIsSignedIn(t *testing.T) {
	// Given notes signed in to with mcp connect
	f := connectHome(t)
	connectNotes(t, f)

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", f.home)

	// Then notes answers with its one tool and is signed in
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	want := "notes: url " + f.oauth.MCPURL + "\n  answers: yes, 1 tools\n  sign-in: signed in\n"
	if !strings.HasPrefix(stdout, want) {
		t.Errorf("stdout = %q, want it to start with %q", stdout, want)
	}
}

func TestMCPList_SaysAServerWhoseAccessEndedAndCannotBeRenewedNeedsASignIn(t *testing.T) {
	// Given notes signed in to with mcp connect, whose access then ran out, and whose token endpoint refuses renewal
	f := connectHome(t)
	connectNotes(t, f)
	f.oauth.Expire()
	f.oauth.RefuseRefresh()

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", f.home)

	// Then notes is not answering and needs a sign-in with mcp connect, after one refused renewal
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if !strings.HasPrefix(stdout, "notes: url "+f.oauth.MCPURL+"\n  answers: no: ") ||
		!strings.Contains(stdout, "\n  sign-in: needed; run schematicx mcp connect notes\n") {
		t.Errorf("stdout = %q, want notes not answering and needing a sign-in", stdout)
	}
	if f.oauth.Refreshes() != 1 {
		t.Errorf("refreshes = %d, want 1", f.oauth.Refreshes())
	}
}

func TestMCPList_ShowsNoSignInForAServerWithTokenEnvOrAProgram(t *testing.T) {
	// Given sentry at a url with token_env, and aws reached by a program
	sentry := startFakeMCPServer(t)
	t.Setenv("SENTRY_TOKEN", fakeToken)
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  sentry:\n    url: %s\n    token_env: SENTRY_TOKEN\n"+
		"  aws:\n    command: ['false']\n", mcpDefinition(t, "read_pr"), sentry))

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", home)

	// Then neither has a sign-in line
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if strings.Contains(stdout, "sign-in") {
		t.Errorf("stdout = %q, want no sign-in line", stdout)
	}
}

func TestMCPList_ShowsNoSignInForAServerAtAURLThatAnswersWithoutAccess(t *testing.T) {
	// Given wiki, a server at a url without token_env that answers without any access
	wiki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	t.Cleanup(wiki.Close)
	home, _ := mcpHome(t, fmt.Sprintf("definition: %q\nmcp_servers:\n  wiki:\n    url: %s\n",
		mcpDefinition(t, "read_pr"), wiki.URL+"/mcp"))

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", home)

	// Then wiki answers and has no sign-in line
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	if !strings.Contains(stdout, "  answers: yes, 2 tools\n") || strings.Contains(stdout, "sign-in") {
		t.Errorf("stdout = %q, want wiki answering without a sign-in line", stdout)
	}
}

func TestMCPList_SendsNoAccessToAnotherAddressUnderTheSameName(t *testing.T) {
	// Given notes signed in to with mcp connect, whose url in config.yaml then names another server
	f := connectHome(t)
	connectNotes(t, f)
	other := mcpauthtest.New(t, mcpauthtest.Options{})
	rewriteConfig(t, f.home, func(c *config.Config) {
		c.MCPServers = map[string]config.MCPServer{"notes": {URL: other.MCPURL}}
	})

	// When listing the servers
	code, stdout, _ := runCommand("mcp", "list", "--home", f.home)

	// Then the other server got no request with access, and notes needs a sign-in
	if code != 0 {
		t.Errorf("mcp list = %d, want 0", code)
	}
	for _, authorization := range other.Authorizations() {
		if authorization != "" {
			t.Errorf("the other server got Authorization %q, want none", authorization)
		}
	}
	if !strings.Contains(stdout, "\n  sign-in: needed; run schematicx mcp connect notes\n") {
		t.Errorf("stdout = %q, want notes needing a sign-in", stdout)
	}
}

func TestMCPRemove_RemovesTheSignedInAccessOfTheServer(t *testing.T) {
	// Given notes, signed in to with mcp connect, used by no station
	f := connectHome(t)
	connectNotes(t, f)
	rewriteConfig(t, f.home, func(c *config.Config) { c.Definition = mcpDefinition(t, "read_pr") })

	// When removing notes
	code, _, stderr := runCommand("mcp", "remove", "notes", "--home", f.home)

	// Then it exits 0 and its access is no longer stored
	if code != 0 {
		t.Fatalf("mcp remove = %d, stderr %q; want 0", code, stderr)
	}
	assertNoAccessFile(t, f.home)
}

func TestMCPRemove_KeepsTheServerInTheConfigWhenItsAccessCannotBeDeleted(t *testing.T) {
	// Given notes, used by no station, whose access file is a folder that cannot be deleted
	f := connectHome(t)
	connectNotes(t, f)
	rewriteConfig(t, f.home, func(c *config.Config) { c.Definition = mcpDefinition(t, "read_pr") })
	if err := os.Remove(accessFile(f.home)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(accessFile(f.home), "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(f.home, "config.yaml")
	before := readBytes(t, configPath)

	// When removing notes
	code, _, stderr := runCommand("mcp", "remove", "notes", "--home", f.home)

	// Then it exits 1 saying the access could not be deleted and nothing was removed, and config.yaml is unchanged
	if code != 1 {
		t.Fatalf("mcp remove = %d; want 1", code)
	}
	for _, want := range []string{"signed-in access of mcp server notes could not be deleted", "nothing was removed"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q; want it to contain %q", stderr, want)
		}
	}
	if diff := cmp.Diff(before, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
}

func TestMCPRemove_RemovesTheServerWhenRunAgainAfterItsAccessCouldNotBeDeleted(t *testing.T) {
	// Given notes, used by no station, whose first removal failed on an access file that could not be deleted
	f := connectHome(t)
	connectNotes(t, f)
	rewriteConfig(t, f.home, func(c *config.Config) { c.Definition = mcpDefinition(t, "read_pr") })
	if err := os.Remove(accessFile(f.home)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(accessFile(f.home), "kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCommand("mcp", "remove", "notes", "--home", f.home); code != 1 {
		t.Fatalf("first mcp remove = %d, stderr %q; want 1", code, stderr)
	}
	if err := os.RemoveAll(accessFile(f.home)); err != nil {
		t.Fatal(err)
	}

	// When removing notes again
	code, _, stderr := runCommand("mcp", "remove", "notes", "--home", f.home)

	// Then it exits 0, no access is stored and the config has no server notes
	if code != 0 {
		t.Fatalf("mcp remove = %d, stderr %q; want 0", code, stderr)
	}
	assertNoAccessFile(t, f.home)
	cfg, err := config.Load(filepath.Join(f.home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.MCPServers["notes"]; ok {
		t.Errorf("config.yaml still has mcp server notes")
	}
}

func TestMCPRemove_KeepsTheSignedInAccessWhenTheConfigEditIsRefused(t *testing.T) {
	// Given notes, signed in to and used by no station, in a config.yaml whose mcp_servers is flow style
	f := connectHome(t)
	connectNotes(t, f)
	rewriteConfig(t, f.home, func(c *config.Config) { c.Definition = mcpDefinition(t, "read_pr") })
	configPath := filepath.Join(f.home, "config.yaml")
	var kept []string
	inServers := false
	for line := range strings.Lines(string(readBytes(t, configPath))) {
		switch {
		case strings.HasPrefix(line, "mcp_servers:"):
			inServers = true
			kept = append(kept, fmt.Sprintf("mcp_servers: {notes: {url: %q}}\n", f.oauth.MCPURL))
		case inServers && strings.HasPrefix(line, " "):
		default:
			inServers = false
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(configPath, []byte(strings.Join(kept, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	before := readBytes(t, configPath)

	// When removing notes
	code, _, stderr := runCommand("mcp", "remove", "notes", "--home", f.home)

	// Then it exits 1, config.yaml is unchanged and the access is still stored
	if code != 1 {
		t.Fatalf("mcp remove = %d, stderr %q; want 1", code, stderr)
	}
	if diff := cmp.Diff(before, readBytes(t, configPath)); diff != "" {
		t.Errorf("config.yaml (-before +after):\n%s", diff)
	}
	if _, err := os.Stat(accessFile(f.home)); err != nil {
		t.Errorf("access file: %v, want it kept", err)
	}
}
