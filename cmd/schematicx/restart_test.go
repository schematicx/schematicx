package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
)

// childEngineEnv holds the childEngine a test binary started with it serves as `schematicx engine start` does.
const childEngineEnv = "SCHEMATICX_TEST_CHILD_ENGINE"

// childEngine is the home and address of an engine alone run in a process of its own, which reaches GitHub only
// through a gateway.
type childEngine struct {
	Home   string `json:"home"`
	Listen string `json:"listen"`
	// Log writes the engine's log on stderr instead of discarding it.
	Log bool `json:"log,omitempty"`
	// JobLease and GatewayWait are the startOptions of the same names.
	JobLease    time.Duration `json:"jobLease,omitempty"`
	GatewayWait time.Duration `json:"gatewayWait,omitempty"`
	// Inherited serves on the listener the process got as fd 3 instead of opening Listen.
	Inherited bool `json:"inherited,omitempty"`
}

// runChildEngine serves the childEngine in childEngineEnv until the process gets SIGTERM, as `schematicx engine start`
// does, or is killed, printing its address once it has recovered, and exits; without the variable it returns.
func runChildEngine() {
	value := os.Getenv(childEngineEnv)
	if value == "" {
		return
	}
	var c childEngine
	if err := json.Unmarshal([]byte(value), &c); err != nil {
		fmt.Fprintln(os.Stderr, "child engine:", err)
		os.Exit(1)
	}
	opts := startOptions{
		home: c.Home, pollInterval: 10 * time.Millisecond, engineOnly: true, jobLease: c.JobLease, gatewayWait: c.GatewayWait,
	}
	logOut := io.Discard
	if c.Log {
		logOut = os.Stderr
	}
	listen := func(string) (net.Listener, error) {
		if c.Inherited {
			return net.FileListener(os.NewFile(3, "inherited listener"))
		}
		var lc net.ListenConfig
		return lc.Listen(context.Background(), "tcp", c.Listen)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	code := serveHome(ctx, opts, listen, os.Stdout, os.Stderr, slog.New(slog.NewTextHandler(logOut, nil)))
	stop()
	os.Exit(code)
}

// keptListener is a listener on a port of its own that stays open until the test's end, so that no other server can
// take its address while child engines start and stop on it.
func keptListener(t *testing.T) *net.TCPListener {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	tcp, ok := l.(*net.TCPListener)
	if !ok {
		t.Fatalf("listener %T is not TCP", l)
	}
	return tcp
}

// listenerFile is a copy of l's socket for a child process, which the caller closes once the child has started.
func listenerFile(t *testing.T, l *net.TCPListener) *os.File {
	t.Helper()
	f, err := l.File()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// startChildEngine runs c in a process of its own, serving on l, and returns its base URL once it has recovered, and
// a stop of the process with SIGTERM, as an update stops it, that waits for its end and returns its exit code, -1 when
// it had to be killed. l stays open in the test, so the address is never free between one child and the next.
func startChildEngine(t *testing.T, c childEngine, l *net.TCPListener) (string, func() int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c.Listen, c.Inherited = l.Addr().String(), true
	value, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	file := listenerFile(t, l)
	defer func() { _ = file.Close() }()
	cmd := exec.CommandContext(t.Context(), self)
	cmd.Env = append(os.Environ(), childEngineEnv+"="+string(value))
	cmd.ExtraFiles = []*os.File{file}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	addr := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		addr <- strings.TrimSpace(line)
		_, _ = io.Copy(io.Discard, stdout)
	}()
	go func() {
		defer close(waited)
		_ = cmd.Wait()
	}()
	kill := func() {
		_ = cmd.Process.Kill()
		<-waited
	}
	t.Cleanup(kill)
	terminate := func() int {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Errorf("send SIGTERM to the child engine: %v", err)
		}
		select {
		case <-waited:
		case <-time.After(30 * time.Second):
			kill()
			t.Errorf("the child engine did not stop within 30s of SIGTERM; stderr %q", stderr.String())
		}
		return cmd.ProcessState.ExitCode()
	}
	select {
	case base := <-addr:
		if base == "" {
			kill()
			t.Fatalf("the child engine printed no address; stderr %q", stderr.String())
		}
		return strings.TrimSuffix(base, "/"), terminate
	case <-time.After(30 * time.Second):
		kill()
		t.Fatalf("the child engine did not recover within 30s; stderr %q", stderr.String())
		return "", nil
	}
}

// waitDetail reads M-1 from the engine at base until done holds for it, failing the test after 30 seconds.
func waitDetail(t *testing.T, base string, cookie *http.Cookie, what string, done func(detailWire) bool) detailWire {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		d := getDetail(t, base, cookie)
		if done(d) {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not get %s; it reads %+v", what, d)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEngineRestart_TheRunnersAgentGoesOnAndItsRunEndsDoneWithEachOutputOnceAndOnePost(t *testing.T) {
	// Given the engine alone in a process of its own, a gateway beside it and a separate runner, on a home whose minimal factory builds
	// issue 7 as M-1 and opens its PR, and a claude that says one thing, says a second thing and opens the PR once the
	// engine's process has stopped, says a third once it has started again, then calls finish
	records := t.TempDir()
	began := filepath.Join(records, "began")
	stopped, restarted := filepath.Join(records, "stopped"), filepath.Join(records, "restarted")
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
	writeFile(t, stations, "build.md", "---\nstarts_on: { label: ready }\ntools: [Bash, open_pr]\nnext: end\n---\n"+
		"Build the widget and open its pull request.\n")
	fakeGitHub := &mergingGitHub{origin: cloneOrigin(config.Repo{Path: clone})}
	gitHubServer := httptest.NewServer(fakeGitHub)
	t.Cleanup(gitHubServer.Close)
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+`say() {
  printf '{"type":"assistant","message":{"id":"msg_%s","type":"message","role":"assistant",'`+
		`'"content":[{"type":"text","text":"%s"}]}}\n' "$1" "$2"
}
head -n 1 '`+stream+`'
say 1 "Before the restart."
echo widget > widget.txt && git add widget.txt &&
  git -c user.name=test -c user.email=test commit --quiet -m "Add a widget" || exit 7
touch '`+began+`'
while [ ! -e '`+stopped+`' ]; do sleep 0.01; done
say 2 "While the engine is away."
tool open_pr '{}'
while [ ! -e '`+restarted+`' ]; do sleep 0.01; done
say 3 "After the restart."
finish_ok; tail -n 1 '`+stream+"'")
	// The gateway is started first, as it waits for an engine that is not there yet.
	listener := keptListener(t)
	engine := childEngine{Home: home, Listen: listener.Addr().String()}
	gw := startGatewayOn(t, gatewayFolder(t, "http://"+engine.Listen, ""), gitHubServer.URL,
		map[string]string{"acme/widgets": fakeGitHub.origin})
	_, stopEngine := startChildEngine(t, engine, listener)
	runnerDir := t.TempDir()
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), runnerDir)
	runnerOpts, ok := parseRunnerStart([]string{"--dir", runnerDir, "--gateway", gw, "--name", "laptop"}, io.Discard)
	if !ok {
		t.Fatal("runner start's flags did not parse")
	}
	runnerCtx, stopRunner := context.WithCancel(t.Context())
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		serveRunner(runnerCtx, nil, runnerOpts, io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() {
		stopRunner()
		<-runnerDone
	})
	waitForFile(t, began)

	// When the engine's process stops with SIGTERM while the agent works on and calls open_pr, the engine starts again
	// on the same address and database, and the agent goes on until it finishes
	stopEngine()
	if err := os.WriteFile(stopped, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startChildEngine(t, engine, listener)
	cookie := signInCookie(t, base, token)
	if d := getDetail(t, base, cookie); d.Status != "running" {
		t.Fatalf("M-1 after the restart = %+v, want running", d)
	}
	if err := os.WriteFile(restarted, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	detail := waitDetail(t, base, cookie, "an end", func(d detailWire) bool { return d.Status != "running" })

	// Then M-1 ends done, its entries hold each thing the agent said once and in order and the finish handed in after
	// the restart, and its PR was opened once
	if detail.Status != "done" {
		t.Errorf("M-1 = %+v, want done", detail)
	}
	var said []string
	ends := 0
	for _, e := range detail.Run.Entries {
		switch e.Kind {
		case "message":
			said = append(said, e.Text)
		case "done":
			ends++
		}
	}
	want := []string{"Before the restart.", "While the engine is away.", "After the restart."}
	if diff := cmp.Diff(want, said); diff != "" {
		t.Errorf("what the agent said in M-1's entries (-want +got):\n%s\nentries: %+v", diff, detail.Run.Entries)
	}
	if ends != 1 {
		t.Errorf("done entries = %d, want 1; entries: %+v", ends, detail.Run.Entries)
	}
	if got := fakeGitHub.openedPulls(); got != 1 {
		t.Errorf("pull requests opened = %d, want 1", got)
	}
}
