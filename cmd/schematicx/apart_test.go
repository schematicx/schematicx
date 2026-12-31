package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

// childRunnerEnv holds the childRunner a test binary started with it serves as `schematicx runner start` does.
const childRunnerEnv = "SCHEMATICX_TEST_CHILD_RUNNER"

// childRunner is a runner in a process of its own, logging on stderr.
type childRunner struct {
	Dir     string `json:"dir"`
	Gateway string `json:"gateway"`
	// Dials is a file each address the runner dials is appended to, one per line.
	Dials string `json:"dials"`
}

// runChildRunner serves the childRunner in childRunnerEnv as `schematicx runner start` does, until SIGINT or SIGTERM,
// and exits; without the variable it returns.
func runChildRunner() {
	value := os.Getenv(childRunnerEnv)
	if value == "" {
		return
	}
	var c childRunner
	if err := json.Unmarshal([]byte(value), &c); err != nil {
		fmt.Fprintln(os.Stderr, "child runner:", err)
		os.Exit(1)
	}
	opts, ok := parseRunnerStart([]string{"--dir", c.Dir, "--gateway", c.Gateway, "--name", "laptop"}, os.Stderr)
	if !ok {
		os.Exit(2)
	}
	opts.dial = recordingDial(c.Dials)
	os.Exit(runnerStart(opts, os.Stderr, slog.New(slog.NewTextHandler(os.Stderr, nil))))
}

// recordingDial dials as a net.Dialer does, first appending the address to the file at path.
func recordingDial(path string) dialer {
	var d net.Dialer
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		_, err = fmt.Fprintln(f, addr)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		return d.DialContext(ctx, network, addr)
	}
}

// dialled are the addresses recorded at path, none when it does not exist.
func dialled(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

// childProcess is a run of the test binary with env as its whole environment.
type childProcess struct {
	cmd            *exec.Cmd
	stdout, stderr *syncBuffer
	waited         chan struct{}
}

// startChild starts the test binary with env and extra as its files from fd 3 on, and closes extra once it has started.
func startChild(t *testing.T, env []string, extra ...*os.File) *childProcess {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &childProcess{
		cmd: exec.CommandContext(t.Context(), self), stdout: &syncBuffer{}, stderr: &syncBuffer{},
		waited: make(chan struct{}),
	}
	c.cmd.Env, c.cmd.Stdout, c.cmd.Stderr, c.cmd.ExtraFiles = env, c.stdout, c.stderr, extra
	err = c.cmd.Start()
	for _, f := range extra {
		_ = f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(c.waited)
		_ = c.cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = c.cmd.Process.Kill()
		<-c.waited
	})
	return c
}

// stop ends the process with SIGTERM, failing the test when it has not exited within 30 seconds.
func (c *childProcess) stop(t *testing.T, what string) {
	t.Helper()
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Errorf("send SIGTERM to the %s: %v", what, err)
	}
	select {
	case <-c.waited:
	case <-time.After(30 * time.Second):
		t.Errorf("the %s did not stop within 30s of SIGTERM; stderr %q", what, c.stderr.String())
	}
}

// apartEnv is the test's environment without the variables in drop, with bin first on PATH and the variables in child.
func apartEnv(bin string, drop []string, child ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case slices.Contains(drop, name):
		case name == "PATH":
			env = append(env, "PATH="+bin+string(os.PathListSeparator)+value)
		default:
			env = append(env, kv)
		}
	}
	return append(env, child...)
}

// filesHolding are the files under dir whose bytes hold any of markers.
func filesHolding(t *testing.T, dir string, markers ...string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, marker := range markers {
			if bytes.Contains(data, []byte(marker)) {
				found = append(found, path)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// aboutAKey matches output that names a GitHub token variable, gh's login, or a token that is missing.
var aboutAKey = regexp.MustCompile(`GITHUB_TOKEN|GH_TOKEN|ALTAIR_TOKEN|(?i)gh auth|` +
	`(?i)\b(missing|no|unset|empty|without)\b[^\n]{0,40}\btoken`)

// environOf is the environment of c's running process, and false where the system shows no process's environment.
func environOf(t *testing.T, c *childProcess) (string, bool) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(c.cmd.Process.Pid), "environ"))
	if err != nil {
		t.Fatalf("read the environment of process %d: %v", c.cmd.Process.Pid, err)
	}
	return string(data), true
}

func TestApartPrograms_TheEngineAndTheRunnerReachNoGitHubKeyAndOnlyTheirAllowedAddresses(t *testing.T) {
	// Given the engine alone and a runner, each in a process of its own that the kernel refuses a connection to the
	// gateway and to the engine, respectively, also from the programs it starts, without GITHUB_TOKEN, GH_TOKEN or the identity
	// altair's token and with a gh on PATH that records its calls, a gateway beside them holding GITHUB_TOKEN and
	// ALTAIR_TOKEN with marker values in front of a fake GitHub that admits issue 7 as M-1 and merges PR #5, and knows
	// altair's token as altair-bot, and holding the Jira access in JIRA_AUTHORIZATION with a marker value, on a home
	// whose config.yaml polls Jira and whose minimal factory builds M-1 and opens its PR at build and merges it at merge, and a claude that commits and
	// calls open_pr at build and merge_pr at merge, recording its environment
	const mainMarker, identityMarker = "ghp_main-marker-5f1c", "ghp_altair-marker-9d2e"
	const jiraMarker = "amlyYS1hY2Nlc3MtbWFya2VyLTRiN2E="
	clone := gitClone(t)
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	var stations string
	rewriteConfig(t, home, func(c *config.Config) {
		stations = filepath.Join(c.Definition, "factories", "minimal", "stations")
	})
	if err := os.Remove(filepath.Join(stations, "answer.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, stations, "build.md", "---\nstarts_on: { label: ready }\ntools: [Bash, open_pr]\nnext: merge\n---\n"+
		"Build the widget and open its pull request.\n")
	writeFile(t, stations, "merge.md", "---\ntools: [merge_pr]\nnext: { to: end, requires: {} }\n---\n"+
		"Merge the pull request.\n")
	fakeGitHub := &mergingGitHub{origin: cloneOrigin(config.Repo{Path: clone})}
	gitHubServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" && strings.Contains(r.Header.Get("Authorization"), identityMarker) {
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"altair-bot"}}}`)
			return
		}
		fakeGitHub.ServeHTTP(w, r)
	}))
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	records := t.TempDir()
	agentEnv := filepath.Join(records, "agent-env")
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"env >> '"+agentEnv+"'\n"+`case "$prompt" in
*"Build the widget and open its pull request."*)
  echo widget > widget.txt && git add widget.txt &&
    git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
  tool open_pr '{}' ;;
*) tool merge_pr '{}' ;;
esac
finish_ok; cat '`+stream+"'")
	ghCalls := filepath.Join(records, "gh-calls")
	bin := t.TempDir()
	writeFile(t, bin, "gh", "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+ghCalls+"'\nexit 1\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	var jiraSearches atomic.Int64
	jiraServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/api/3/search/jql" {
			jiraSearches.Add(1)
		}
		_, _ = io.WriteString(w, `{"accountId":"acc-factory","issues":[]}`)
	}))
	t.Cleanup(jiraServer.Close)
	rewriteConfig(t, home, func(c *config.Config) {
		c.Jira = &config.Jira{
			Site: jiraServer.URL, TokenEnv: config.DefaultJiraTokenEnv,
			Projects: []config.JiraProject{{Key: "ABC", Repo: "acme/widgets"}},
		}
	})
	// The gateway reads it once as it starts.
	t.Setenv(config.DefaultJiraTokenEnv, jiraMarker)
	listener := keptListener(t)
	engine := childEngine{Home: home, Log: true}
	gw := startGatewayOn(t, gatewayFolder(t, "http://"+listener.Addr().String(),
		"may_merge: [acme/widgets]\nidentities:\n  altair: { token_env: ALTAIR_TOKEN }\n"+
			"jira: { site: '"+jiraServer.URL+"', token_env: "+config.DefaultJiraTokenEnv+" }\n"), gitHubServer.URL,
		map[string]string{"acme/widgets": fakeGitHub.origin})
	t.Setenv("GITHUB_TOKEN", mainMarker)
	t.Setenv("ALTAIR_TOKEN", identityMarker)
	keys := []string{"GITHUB_TOKEN", "GH_TOKEN", "ALTAIR_TOKEN", config.DefaultJiraTokenEnv}
	engineValue, err := json.Marshal(engine)
	if err != nil {
		t.Fatal(err)
	}
	gatewayURL, err := url.Parse(gw)
	if err != nil {
		t.Fatal(err)
	}
	engineProbe, runnerProbe := filepath.Join(records, "engine-probe"), filepath.Join(records, "runner-probe")
	engineWall := walled(t, gatewayURL.Host, engineProbe)
	engineProcess := startChild(t, apartEnv(bin, keys, append(engineWall, childEngineEnv+"="+string(engineValue))...),
		listenerFile(t, listener))
	runnerDir := t.TempDir()
	placeClone(t, fakeGitHub.origin, runnerDir)
	runner := childRunner{Dir: runnerDir, Gateway: gw, Dials: filepath.Join(records, "runner-dials")}
	runnerValue, err := json.Marshal(runner)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	waitForServer(t, engineProcess, base)
	runnerWall := walled(t, listener.Addr().String(), runnerProbe)
	runnerProcess := startChild(t, apartEnv(bin, keys, append(runnerWall, childRunnerEnv+"="+string(runnerValue))...))

	// When the engine runs M-1 until it ends and has searched Jira through the gateway, the engine's and the runner's environments are read, and the runner and
	// the engine stop
	cookie := signInCookie(t, base, token)
	detail := waitDetail(t, base, cookie, "an end", func(d detailWire) bool {
		return d.Status == "done" || d.Status == "failed"
	})
	for deadline := time.Now().Add(30 * time.Second); jiraSearches.Load() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the engine searched no Jira within 30s; stderr %q", engineProcess.stderr.String())
		}
	}
	environs := map[string]string{}
	for name, c := range map[string]*childProcess{"engine": engineProcess, "runner": runnerProcess} {
		if environ, ok := environOf(t, c); ok {
			environs["the "+name+"'s environment"] = environ
		}
	}
	runnerProcess.stop(t, "runner")
	engineProcess.stop(t, "engine")

	// Then M-1 ended done with PR #5 merged once, both walls stood, the runner dialled only the gateway, neither
	// holds or prints a marker or says anything about a key, neither they nor the agent's programs have the Jira
	// marker in their environment, and gh never ran
	if detail.Status != "done" {
		t.Errorf("M-1 = %+v, want done; runner stderr %q", detail, runnerProcess.stderr.String())
	}
	if merges, _ := fakeGitHub.recorded(); len(merges) != 1 {
		t.Errorf("merges asked = %v, want one", merges)
	}
	wantWalled(t, "engine", engineWall, engineProbe)
	wantWalled(t, "runner", runnerWall, runnerProbe)
	runnerDials := dialled(t, runner.Dials)
	if len(runnerDials) == 0 || slices.ContainsFunc(runnerDials, func(a string) bool { return a != gatewayURL.Host }) {
		t.Errorf("the runner dialled %v, want only the gateway's %s", runnerDials, gatewayURL.Host)
	}
	for name, dir := range map[string]string{"the engine's home": home, "the runner's folder": runnerDir} {
		if found := filesHolding(t, dir, mainMarker, identityMarker, jiraMarker); len(found) != 0 {
			t.Errorf("%s holds a GitHub token in %v", name, found)
		}
	}
	for name, out := range map[string]string{
		"engine stdout": engineProcess.stdout.String(), "engine stderr": engineProcess.stderr.String(),
		"runner stdout": runnerProcess.stdout.String(), "runner stderr": runnerProcess.stderr.String(),
	} {
		if strings.Contains(out, mainMarker) || strings.Contains(out, identityMarker) {
			t.Errorf("the %s holds a GitHub token: %q", name, out)
		}
		if strings.Contains(out, jiraMarker) {
			t.Errorf("the %s holds the Jira access: %q", name, out)
		}
		if found := aboutAKey.FindAllString(out, -1); len(found) != 0 {
			t.Errorf("the %s speaks of a GitHub key: %q", name, found)
		}
	}
	environs["the agent's environment"] = readBytes(t, agentEnv)
	for name, environ := range environs {
		if strings.Contains(environ, jiraMarker) {
			t.Errorf("%s holds the Jira access", name)
		}
	}
	if calls, err := os.ReadFile(ghCalls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("gh ran: %q, %v; want never", calls, err)
	}
}

// waitForServer waits until the engine in c has printed its address base, failing the test after 30 seconds.
func waitForServer(t *testing.T, c *childProcess, base string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(c.stdout.String(), base) {
		select {
		case <-c.waited:
			t.Fatalf("the engine exited; stderr %q", c.stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the engine printed no address within 30s; stderr %q", c.stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
