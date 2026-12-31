package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

type runnerResult struct {
	code   int
	stderr string
}

// startRunner runs `schematicx runner start` with args until the returned stop, which waits for it to return.
func startRunner(t *testing.T, args ...string) func() runnerResult {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var errOut bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- serveRunnerArgs(ctx, args, &errOut)
	}()
	stop := sync.OnceValue(func() runnerResult {
		cancel()
		return runnerResult{code: <-done, stderr: errOut.String()}
	})
	t.Cleanup(func() { stop() })
	return stop
}

// serveRunnerArgs serves the runner with runner start's args under ctx.
func serveRunnerArgs(ctx context.Context, args []string, stderr io.Writer) int {
	opts, ok := parseRunnerStart(args, stderr)
	if !ok {
		return 2
	}
	return serveRunner(ctx, nil, opts, stderr, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// placeClone clones origin into the runner's folder dir as its clone of acme/widgets, with a name and e-mail to
// commit with.
func placeClone(t *testing.T, origin, dir string) {
	t.Helper()
	clone := filepath.Join(dir, "clones", "acme", "widgets")
	for _, args := range [][]string{
		{"clone", "--quiet", origin, clone},
		{"-C", clone, "config", "user.name", "test"},
		{"-C", clone, "config", "user.email", "test@example.com"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRunnerStart_TakesALabelledTicketThroughAStationWhoseAgentReachesOnlyTheRelay(t *testing.T) {
	// Given the engine alone serving a home whose fake GitHub admits issue 7 as M-1, its gateway holding GitHub's key in
	// GITHUB_TOKEN, a runner folder holding the clone of acme/widgets, and a fake claude that records its environment,
	// arguments, MCP config and worktree's origin, then reports and finishes
	records := t.TempDir()
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+
		"env > '"+records+"/env'\n"+
		"printf '%s\\n' \"$@\" > '"+records+"/args'\n"+
		"printf '%s' \"$mcp_config\" > '"+records+"/mcp'\n"+
		"git config --get remote.origin.url > '"+records+"/origin'\n"+
		"tool report '{\"progress\":\"Adding the widget.\"}' '"+records+"/report'\n"+
		"finish_ok; cat '"+stream+"'")
	home, clone, token, opts := runHome(t)
	t.Setenv("GH_TOKEN", "")
	if err := os.Unsetenv("GH_TOKEN"); err != nil {
		t.Fatal(err)
	}
	base, gw := startEngineAndGateway(t, opts, "")
	dir := t.TempDir()
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), dir)
	// The runner knows only the gateway's address, which it keeps from its agents.
	t.Setenv("SCHEMATICX_TEST_GATEWAY", gw)

	// When the runner starts on the folder for the gateway and M-1's run is read until it ends
	stopRunner := startRunner(t, "--dir", dir, "--gateway", gw, "--name", "laptop")
	cookie := signInCookie(t, base, token)
	d := getDetail(t, base, cookie)
	for deadline := time.Now().Add(30 * time.Second); d.Status != "done" && d.Status != "failed"; {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end; it reads %+v", d)
		}
		time.Sleep(20 * time.Millisecond)
		d = getDetail(t, base, cookie)
	}

	// Then the run ended done, the agent's report call was answered, its environment, arguments and MCP config hold
	// neither the runner key, GitHub's key nor the gateway's address, nor the engine's, which the runner was not given,
	// its MCP config names the relay, and its worktree's origin is the relay's address of acme/widgets
	if d.Status != "done" {
		t.Errorf("M-1 = %+v on %s, want done", d, filepath.Base(home))
	}
	if report, err := os.ReadFile(filepath.Join(records, "report")); err != nil ||
		!strings.Contains(string(report), `"result"`) || strings.Contains(string(report), `"isError":true`) {
		t.Errorf("the agent's report call answered %q, %v; want a result", report, err)
	}
	engineHost, gatewayHost := strings.TrimPrefix(base, "http://"), strings.TrimPrefix(gw, "http://")
	for _, name := range []string{"env", "args", "mcp"} {
		data, err := os.ReadFile(filepath.Join(records, name))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.Contains(line, "the-runners-key") || strings.Contains(line, engineHost) ||
				strings.Contains(line, gatewayHost) || strings.HasPrefix(line, "GITHUB_TOKEN=") {
				t.Errorf("the agent's %s holds %q, want neither the keys, the engine's address %s nor the gateway's %s",
					name, line, engineHost, gatewayHost)
			}
		}
	}
	mcp, _ := os.ReadFile(filepath.Join(records, "mcp"))
	_, url, found := strings.Cut(string(mcp), `"url":"`)
	relay, _, ok := strings.Cut(url, "/mcp/")
	if !found || !ok || !strings.HasPrefix(relay, "http://127.0.0.1:") {
		t.Fatalf("the agent's MCP config = %q, want the relay's endpoint", mcp)
	}
	origin, _ := os.ReadFile(filepath.Join(records, "origin"))
	if got, want := strings.TrimSpace(string(origin)), relay+"/git/acme/widgets.git"; got != want {
		t.Errorf("the worktree's origin = %q, want the relay's %q", got, want)
	}
	if result := stopRunner(); result.code != 0 {
		t.Errorf("runner start = %d, stderr %q; want 0", result.code, result.stderr)
	}
}

func TestRunnerStart_KeepsAJiraAccessInItsEnvironmentFromTheAgent(t *testing.T) {
	// Given an engine and its gateway admitting issue 7 as M-1, a runner folder with the clone, the Jira access in
	// JIRA_AUTHORIZATION where the runner runs, and a claude that records its environment and finishes
	const marker = "amlyYS1ydW5uZXItbWFya2VyLTNlOGY="
	envFile := filepath.Join(t.TempDir(), "env")
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"env > '"+envFile+"'\nfinish_ok; cat '"+stream+"'")
	_, clone, token, opts := runHome(t)
	base, gw := startEngineAndGateway(t, opts, "")
	dir := t.TempDir()
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), dir)
	t.Setenv(config.DefaultJiraTokenEnv, marker)

	// When the runner starts and M-1 runs until it ends
	startRunner(t, "--dir", dir, "--gateway", gw, "--name", "laptop")
	waitDetail(t, base, signInCookie(t, base, token), "M-1's end", func(d detailWire) bool {
		return d.Status == "done" || d.Status == "failed"
	})

	// Then the agent ran without the access in its environment
	env := readBytes(t, envFile)
	if env == "" {
		t.Error("the agent recorded no environment, want it run")
	}
	if strings.Contains(env, marker) {
		t.Error("the agent's environment holds the Jira access, want it without")
	}
}

func TestRunnerStart_ExitsNamingTheKeyVariableWithoutIt(t *testing.T) {
	// Given no SCHEMATICX_RUNNER_KEY
	t.Setenv(runnerKeyEnv, "")

	// When running schematicx runner start for an engine
	code, stdout, stderr := runCommand("runner", "start", "--dir", t.TempDir(), "--engine", "http://127.0.0.1:1")

	// Then it exits 1 naming the variable
	if code != 1 || !strings.Contains(stderr, runnerKeyEnv) || stdout != "" {
		t.Errorf("runner start = %d, stdout %q, stderr %q; want 1 naming %s", code, stdout, stderr, runnerKeyEnv)
	}
}

func TestRunnerStart_ExitsNamingGatewayWithoutIt(t *testing.T) {
	// Given the runner key set
	t.Setenv(runnerKeyEnv, "the-runners-key")

	// When running schematicx runner start without --gateway
	code, _, stderr := runCommand("runner", "start", "--dir", t.TempDir())

	// Then it exits non-zero naming --gateway
	if code == 0 || !strings.Contains(stderr, "--gateway") {
		t.Errorf("runner start = %d, stderr %q; want non-zero naming --gateway", code, stderr)
	}
}

func TestRunnerStart_RefusesASecondRunnerOnTheSameFolder(t *testing.T) {
	// Given a runner that announced itself to an engine from a folder
	t.Setenv(runnerKeyEnv, "the-runners-key")
	announced := make(chan struct{}, 1)
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/announce") {
			// An announcement sent again, as the client does after a slow answer, must not hold up the server's close.
			select {
			case announced <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// The server sees the client leave only once the body is read; unread, the handler would hold up Close.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer engine.Close()
	dir := t.TempDir()
	stopFirst := startRunner(t, "--dir", dir, "--engine", engine.URL, "--name", "first")
	defer stopFirst()
	<-announced

	// When a second runner starts on the same folder
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var errOut bytes.Buffer
	code := serveRunnerArgs(ctx, []string{"--dir", dir, "--engine", engine.URL, "--name", "second"}, &errOut)

	// Then it exits 1 naming the folder as in use
	if code != 1 || !strings.Contains(errOut.String(), "already used") {
		t.Errorf("second runner start = %d, stderr %q; want 1 naming the folder in use", code, errOut.String())
	}
}
