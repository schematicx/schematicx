package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/runner"
)

// gatewayFolder is a new folder whose gateway.yaml names the engine at engine and serves acme/widgets, followed by
// extra.
func gatewayFolder(t *testing.T, engine, extra string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, config.GatewayFile, "engine: "+engine+"\nrepos: [acme/widgets]\n"+extra)
	return dir
}

// startGatewayOn serves `schematicx gateway start` on dir, reaching GitHub's API at gitHubURL with GITHUB_TOKEN and
// each repo with git at origins[repo], until the test's cleanups stop it, and returns its address. It sets the runner
// key and GITHUB_TOKEN.
func startGatewayOn(t *testing.T, dir, gitHubURL string, origins map[string]string) string {
	t.Helper()
	return startGatewayLogging(t, dir, gitHubURL, origins, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// startGatewayLogging is startGatewayOn logging to logger.
func startGatewayLogging(t *testing.T, dir, gitHubURL string, origins map[string]string, logger *slog.Logger) string {
	t.Helper()
	gw, stop := startGatewayWith(t, gatewayOptions{
		dir: dir, gitHubURL: gitHubURL,
		gitHubGitURL: func(repo config.Repo) string { return origins[strings.ToLower(repo.GitHub)] },
	}, logger)
	t.Cleanup(func() {
		if result := stop(); result.code != 0 {
			t.Errorf("gateway start = %d, stderr %q; want 0", result.code, result.stderr)
		}
	})
	return gw
}

// startGatewayWith serves `schematicx gateway start` with opts, logging to logger, until the stop it returns or the
// test ends, and returns its address. It sets the runner key and GITHUB_TOKEN.
func startGatewayWith(t *testing.T, opts gatewayOptions, logger *slog.Logger) (string, func() startResult) {
	t.Helper()
	t.Setenv(runnerKeyEnv, "the-runners-key")
	t.Setenv("GITHUB_TOKEN", "t")
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// t.Context() ends before the cleanups, which stop the engine while the gateway still takes its last calls.
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- serveGateway(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, &out, &errOut,
			logger)
	}()
	stop := sync.OnceValue(func() startResult {
		cancel()
		code := <-done
		_ = listener.Close()
		return startResult{code: code, stdout: out.String(), stderr: errOut.String()}
	})
	t.Cleanup(func() { stop() })
	return "http://" + listener.Addr().String(), stop
}

// homeOrigins are the origins of the clones of the repos in home's config.yaml, by owner/repo in lower case.
func homeOrigins(t *testing.T, home string) map[string]string {
	t.Helper()
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	origins := map[string]string{}
	for _, repo := range cfg.Repos {
		origins[strings.ToLower(repo.GitHub)] = cloneOrigin(repo)
	}
	return origins
}

// startEngineAndGateway serves opts' home as `schematicx engine start`, and `schematicx gateway start` for it on
// opts' fake GitHub with gateway.yaml's extra lines, until the test ends, and returns the engine's and the gateway's
// addresses. The engine stops first, as its last calls to GitHub at its stop need the gateway.
func startEngineAndGateway(t *testing.T, opts startOptions, extra string) (engine, gw string) {
	t.Helper()
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly = true
	engine, stopEngine := startWithOptions(t, opts)
	gw = startGatewayOn(t, gatewayFolder(t, engine, extra), opts.github.GitHubURL, homeOrigins(t, opts.home))
	t.Cleanup(func() { stopEngine() })
	waitForApp(t, engine)
	return engine, gw
}

// waitForApp waits until the engine at base serves its app, which it does once a gateway announced its settings.
func waitForApp(t *testing.T, base string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for status, _ := httpGet(t, base+"/"); status != http.StatusOK; status, _ = httpGet(t, base+"/") {
		if time.Now().After(deadline) {
			t.Fatalf("the engine's app answers %d after 30s, want 200", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestThreePrograms_ATicketGoesToAMergedPullRequest(t *testing.T) {
	// Given the engine alone on a home whose minimal factory builds issue 7 on its branch and opens its PR at build,
	// then merges it at merge, a gateway that may merge acme/widgets in front of a fake GitHub that admits issue 7 as
	// M-1 and merges PR #5, a runner reaching only the gateway, and a claude that commits and calls open_pr at build
	// and merge_pr at merge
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
	gitHubServer := httptest.NewServer(fakeGitHub)
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`case "$prompt" in
*"Build the widget and open its pull request."*)
  echo widget > widget.txt && git add widget.txt &&
    git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
  tool open_pr '{}' ;;
*) tool merge_pr '{}' ;;
esac
finish_ok; cat '`+stream+"'")
	engine, gw := startEngineAndGateway(t, startOptions{
		home: home, pollInterval: 10 * time.Millisecond, github: gateway.Tokens{GitHubURL: gitHubServer.URL},
	}, "may_merge: [acme/widgets]\n")
	runnerDir := t.TempDir()
	placeClone(t, fakeGitHub.origin, runnerDir)
	startRunner(t, "--dir", runnerDir, "--gateway", gw, "--name", "laptop")

	// When the engine runs M-1 until it ends
	cookie := signInCookie(t, engine, token)
	detail := getDetail(t, engine, cookie)
	for deadline := time.Now().Add(30 * time.Second); detail.Status != "done"; detail = getDetail(t, engine, cookie) {
		if detail.Status == "failed" || time.Now().After(deadline) {
			_, unknown := fakeGitHub.recorded()
			t.Fatalf("M-1 did not end done; it reads %+v; GitHub got unknown requests %v", detail, unknown)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then PR #5 was squash-merged once at the commit build pushed, and GitHub got only requests it knows
	merges, unknown := fakeGitHub.recorded()
	head := fakeGitHub.headCommit()
	if head == "" {
		t.Errorf("PR #5 has no head commit on origin; want build's commit pushed there")
	}
	if diff := cmp.Diff([]map[string]string{{"merge_method": "squash", "sha": head}}, merges); diff != "" {
		t.Errorf("merges asked (-want +got):\n%s", diff)
	}
	if len(unknown) != 0 {
		t.Errorf("GitHub got requests it does not know: %v", unknown)
	}
}

func TestEngineStart_RefusesIdentitiesOrMayMergeInConfigYAMLNamingGatewayYAML(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*config.Config)
	}{
		{"identities", func(c *config.Config) {
			c.Identities = map[string]config.Identity{"altair": {TokenEnv: "ALTAIR_TOKEN"}}
		}},
		{"may_merge", func(c *config.Config) { c.MayMerge = []string{"acme/widgets"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a home whose config.yaml has tc.name, and the runner key set
			home, _, _, _ := runHome(t)
			rewriteConfig(t, home, tc.change)
			t.Setenv(runnerKeyEnv, "the-runners-key")

			// When running schematicx engine start on it
			code, stdout, stderr := runCommand("engine", "start", "--home", home)

			// Then it exits 2 naming tc.name and gateway.yaml, and prints no address
			if code != 2 || !strings.Contains(stderr, tc.name) || !strings.Contains(stderr, config.GatewayFile) ||
				stdout != "" {
				t.Errorf("engine start = %d, stdout %q, stderr %q; want 2 naming %s and %s", code, stdout, stderr,
					tc.name, config.GatewayFile)
			}
		})
	}
}

// engineExit serves opts' home as the engine alone until it returns by itself, failing the test after 30 seconds, and
// starts a gateway for it with gateway.yaml's repos and extra lines once it listens.
func engineExit(t *testing.T, opts startOptions, repos, extra string) startResult {
	t.Helper()
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly = true
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, &out, &errOut,
			slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	dir := t.TempDir()
	writeFile(t, dir, config.GatewayFile, "engine: http://"+listener.Addr().String()+"\nrepos: "+repos+"\n"+extra)
	startGatewayOn(t, dir, opts.github.GitHubURL, homeOrigins(t, opts.home))
	code := <-done
	if ctx.Err() != nil {
		t.Fatalf("the engine did not return by itself; stderr %q", errOut.String())
	}
	return startResult{code: code, stdout: out.String(), stderr: errOut.String()}
}

func TestEngineStart_ExitsOneNamingARepoOfConfigYAMLTheGatewayDoesNotServe(t *testing.T) {
	// Given the engine alone on a home serving acme/widgets
	_, _, _, opts := runHome(t)

	// When a gateway serving only acme/gadgets announces itself to it
	result := engineExit(t, opts, "[acme/gadgets]", "")

	// Then the engine exits 1 naming acme/widgets, and printed no address
	if result.code != 1 || !strings.Contains(result.stderr, "acme/widgets") || result.stdout != "" {
		t.Errorf("engine start = %d, stdout %q, stderr %q; want 1 naming acme/widgets", result.code, result.stdout,
			result.stderr)
	}
}

func TestEngineStart_ExitsOneNamingAnAnnouncedIdentityThatIsAnOutsideReviewer(t *testing.T) {
	// Given the engine alone on a home whose config.yaml has the outside reviewer altair
	home, _, _, opts := runHome(t)
	rewriteConfig(t, home, func(c *config.Config) { c.OutsideReviewers = map[string]string{"altair": "altair-bot"} })
	t.Setenv("ALTAIR_TOKEN", "ghp_altair")

	// When a gateway holding the identity altair announces itself to it
	result := engineExit(t, opts, "[acme/widgets]", "identities:\n  altair: { token_env: ALTAIR_TOKEN }\n")

	// Then the engine exits 1 naming altair as an outside reviewer
	if result.code != 1 || !strings.Contains(result.stderr, "altair") ||
		!strings.Contains(result.stderr, "outside reviewer") {
		t.Errorf("engine start = %d, stderr %q; want 1 naming altair as an outside reviewer", result.code,
			result.stderr)
	}
}

func TestGatewayStart_ExitsNonZeroWithAMessageForWrongSettings(t *testing.T) {
	for _, tc := range []struct {
		name, gatewayYAML string
		code              int
		want              string
	}{
		{"no gateway.yaml", "", 1, config.GatewayFile},
		{
			"an unknown key", "engine: http://127.0.0.1:1\nrepos: [acme/widgets]\ndefinition: /srv/definition\n", 2,
			"definition",
		},
		{
			"an identity with token_command",
			"engine: http://127.0.0.1:1\nrepos: [acme/widgets]\nidentities:\n  altair: { token_command: [gh] }\n", 2,
			"token_command",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway folder with tc.name, and the runner key set
			dir := t.TempDir()
			if tc.gatewayYAML != "" {
				writeFile(t, dir, config.GatewayFile, tc.gatewayYAML)
			}
			t.Setenv(runnerKeyEnv, "the-runners-key")

			// When running schematicx gateway start on it
			code, stdout, stderr := runCommand("gateway", "start", "--dir", dir)

			// Then it exits tc.code naming what is wrong, and prints no address
			if code != tc.code || !strings.Contains(stderr, tc.want) || stdout != "" {
				t.Errorf("gateway start = %d, stdout %q, stderr %q; want %d naming %q", code, stdout, stderr, tc.code,
					tc.want)
			}
		})
	}
}

func TestGatewayStart_ExitsNamingTheKeyVariableWithoutIt(t *testing.T) {
	// Given a gateway folder and no SCHEMATICX_RUNNER_KEY
	dir := gatewayFolder(t, "http://127.0.0.1:1", "")
	t.Setenv(runnerKeyEnv, "")

	// When running schematicx gateway start on it
	code, stdout, stderr := runCommand("gateway", "start", "--dir", dir)

	// Then it exits 1 naming the variable
	if code != 1 || !strings.Contains(stderr, runnerKeyEnv) || stdout != "" {
		t.Errorf("gateway start = %d, stdout %q, stderr %q; want 1 naming %s", code, stdout, stderr, runnerKeyEnv)
	}
}

func TestGatewayStart_ExitsOneNamingTheKeyVariableWhenTheEngineRefusesItsKey(t *testing.T) {
	// Given a stand-in engine taking the key the-runners-key, and a gateway folder naming it, with another key set
	_, engine := newStandInEngine(t)
	dir := gatewayFolder(t, engine, "")
	t.Setenv(runnerKeyEnv, "a-wrong-key")
	t.Setenv("GITHUB_TOKEN", "t")
	listen := func(string) (net.Listener, error) {
		var lc net.ListenConfig
		return lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// When the gateway starts on the folder
	var out, errOut syncBuffer
	code := serveGateway(ctx, gatewayOptions{dir: dir, gitHubURL: "http://127.0.0.1:1"}, listen, &out, &errOut,
		slog.New(slog.DiscardHandler))

	// Then it exits 1 by itself, before the time limit, naming the key's variable
	if code != 1 || ctx.Err() != nil || !strings.Contains(errOut.String(), runnerKeyEnv) {
		t.Errorf("gateway start = %d after %v, stderr %q; want 1 by itself naming %s", code, ctx.Err(), errOut.String(),
			runnerKeyEnv)
	}
}

// standInEngine serves a board of gateway jobs under the key the gateway takes it with, and records every other
// request as its method and path.
type standInEngine struct {
	// client puts its calls on the board, as an engine does.
	client    *gateway.Client
	mu        sync.Mutex
	requests  []string
	announced chan gatewayjobs.Settings
}

func newStandInEngine(t *testing.T) (*standInEngine, string) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	e := &standInEngine{
		client: gateway.NewClient("the-runners-key", board), announced: make(chan gatewayjobs.Settings, 1),
	}
	jobs := gatewayjobs.NewHandler(board, "the-runners-key", slog.New(slog.DiscardHandler))
	jobs.OnSettings = func(s gatewayjobs.Settings) {
		select {
		case e.announced <- s:
		default:
		}
	}
	mux := http.NewServeMux()
	mux.Handle(gatewayjobs.ProtocolPath, jobs)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.requests = append(e.requests, r.Method+" "+r.URL.Path)
		e.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(func() {
		board.Close()
		server.Close()
	})
	return e, server.URL
}

func (e *standInEngine) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.requests...)
}

func postTo(t *testing.T, url, authorization string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestGatewayStart_AnswersNotFoundWithoutReachingTheEngineForItsAPITheBoardAndTheApp(t *testing.T) {
	// Given a gateway taking the jobs of a stand-in engine, which it announced itself to
	e, engine := newStandInEngine(t)
	gw := startGatewayOn(t, gatewayFolder(t, engine, ""), "http://127.0.0.1:1", nil)
	select {
	case <-e.announced:
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway announced nothing to the engine")
	}

	// When asking the gateway's listener, with the shared key, for the gateway's API, the board and the app's API
	statuses := map[string]int{}
	for _, path := range []string{"/gateway/v1/login", gatewayjobs.ProtocolPath + "take", "/api/work-items"} {
		statuses[path] = postTo(t, gw+path, "Bearer the-runners-key")
	}

	// Then each answers 404 and none reached the engine
	for path, status := range statuses {
		if status != http.StatusNotFound {
			t.Errorf("POST %s through the gateway = %d, want 404", path, status)
		}
	}
	if got := e.got(); len(got) != 0 {
		t.Errorf("the engine got %q, want nothing", got)
	}
}

func TestGatewayStart_PassesTheRunnerAPIAndTheAgentsMCPCallsOnToTheEngine(t *testing.T) {
	// Given a gateway taking the jobs of a stand-in engine
	e, engine := newStandInEngine(t)
	gw := startGatewayOn(t, gatewayFolder(t, engine, ""), "http://127.0.0.1:1", nil)

	// When a runner announces and an agent calls its MCP endpoint through the gateway's listener
	announced := postTo(t, gw+runner.ProtocolPath+"announce", "Bearer the-runners-key")
	called := postTo(t, gw+"/mcp/run-token", "")

	// Then both reached the engine
	want := []string{"POST " + runner.ProtocolPath + "announce", "POST /mcp/run-token"}
	if announced != http.StatusNoContent || called != http.StatusNoContent ||
		strings.Join(e.got(), "\n") != strings.Join(want, "\n") {
		t.Errorf("answers = %d and %d with the engine getting %q, want 204 twice and %q", announced, called, e.got(),
			want)
	}
}

func TestGatewayStart_RefusesAGitFetchWithoutARunsKeyOnItsAddress(t *testing.T) {
	// Given the engine alone serving a home on acme/widgets and its gateway
	_, _, _, opts := runHome(t)
	_, gw := startEngineAndGateway(t, opts, "")

	// When git asks for acme/widgets' refs at the gateway's address without a key
	status := gitInfoRefs(t, gw)

	// Then the gateway refuses it with 403
	if status != http.StatusForbidden {
		t.Errorf("GET %sacme/widgets.git/info/refs = %d, want the gateway's 403", gateway.GitPrefix, status)
	}
}
