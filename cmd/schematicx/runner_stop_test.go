package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/runner"
)

// twoTicketHome is an initialised home serving the git clone of acme/widgets, whose fake GitHub admits issues 7 and 8
// as M-1 and M-2, for an engine of its own.
func twoTicketHome(t *testing.T) (clone, token string, opts startOptions) {
	t.Helper()
	clone = gitClone(t)
	home := t.TempDir()
	token = tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		var issues []string
		for _, n := range []string{"7", "8"} {
			issues = append(issues, `{"number":`+n+`,"title":"Add widget `+n+`","body":"Please",`+
				`"created_at":"2026-12-01T10:00:0`+n+`Z","user":{"login":"octo"},`+
				`"labels":[{"name":"factory:minimal"},{"name":"ready"}]}`)
		}
		_, _ = io.WriteString(w, "["+strings.Join(issues, ",")+"]")
	}))
	t.Cleanup(fakeGitHub.Close)
	return clone, token, startOptions{
		engineOnly: true, home: home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL}, pollInterval: 10 * time.Millisecond,
	}
}

// itemState is a work item as the client shows it: its status, and its agent's number, 0 while it waits for its
// first run, which the client shows as running too.
type itemState struct {
	Status      string `json:"status"`
	AgentNumber int    `json:"agentNumber"`
}

func workItemState(t *testing.T, base string, cookie *http.Cookie, id string) itemState {
	t.Helper()
	body := getWithCookie(t, base+"/api/work-items/"+id, cookie)
	var s itemState
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("GET /api/work-items/%s = %s: %v", id, body, err)
	}
	return s
}

// processGone reports whether pid has exited, counting a zombie no one reaps as exited.
func processGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	_, rest, _ := strings.Cut(string(stat), ") ")
	return strings.HasPrefix(rest, "Z")
}

// stopFixture is an engine with M-1 and M-2 waiting and a runner of one place, started as runner start is, whose
// fake claude starts a child sleep, writes its pid to sleepPID, touches started, and waits for release to finish.
type stopFixture struct {
	base, dir, sleepPID, release string
	cookie                       *http.Cookie
	logs                         *syncBuffer
	// exited is closed once the runner returned result.
	exited           chan struct{}
	result           runnerResult
	running, waiting string
}

func startStopFixture(t *testing.T) *stopFixture {
	t.Helper()
	records := t.TempDir()
	f := &stopFixture{
		sleepPID: filepath.Join(records, "sleep-pid"), release: filepath.Join(records, "release"),
		logs: &syncBuffer{}, exited: make(chan struct{}), dir: t.TempDir(),
	}
	started := filepath.Join(records, "started")
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+
		"[ \"$2\" = ok ] && exit 0\n"+
		"sleep 300 & echo $! > '"+f.sleepPID+"'\n"+
		"touch '"+started+"'\n"+
		"while [ ! -e '"+f.release+"' ]; do sleep 0.01; done\n"+
		"finish_ok; cat '"+stream+"'")
	// Caught here as well, a signal that reaches the test after the runner stopped catching it cannot end the test.
	caught := make(chan os.Signal, 8)
	signal.Notify(caught, os.Interrupt, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(caught) })
	clone, token, opts := twoTicketHome(t)
	base, gw := startEngineAndGateway(t, opts, "")
	f.base = base
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), f.dir)
	args := []string{"--dir", f.dir, "--gateway", gw, "--name", "laptop", "--max-agents", "1"}
	runnerOpts, ok := parseRunnerStart(args, io.Discard)
	if !ok {
		t.Fatal("runner start's flags did not parse")
	}
	go func() {
		var errOut bytes.Buffer
		code := runnerStart(runnerOpts, &errOut, slog.New(slog.NewTextHandler(f.logs, nil)))
		f.result = runnerResult{code: code, stderr: errOut.String()}
		close(f.exited)
	}()
	// The runner catches both signals until it returns, so they stop it rather than the test.
	t.Cleanup(func() {
		select {
		case <-f.exited:
		default:
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
			select {
			case <-f.exited:
			case <-time.After(30 * time.Second):
				t.Error("the runner did not exit after two signals")
			}
		}
	})
	waitForFile(t, started)
	waitForFile(t, f.sleepPID)
	f.cookie = signInCookie(t, base, token)
	for deadline := time.Now().Add(10 * time.Second); f.running == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("neither M-1 nor M-2 has an agent running")
		}
		if workItemState(t, base, f.cookie, "M-1").AgentNumber > 0 {
			f.running, f.waiting = "M-1", "M-2"
		} else if workItemState(t, base, f.cookie, "M-2").AgentNumber > 0 {
			f.running, f.waiting = "M-2", "M-1"
		}
	}
	return f
}

func (f *stopFixture) waitForDrain(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(f.logs.String(), "draining"); {
		if time.Now().After(deadline) {
			t.Fatalf("the runner did not announce itself draining; it logged %s", f.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *stopFixture) sleepGone(t *testing.T) bool {
	t.Helper()
	data, err := os.ReadFile(f.sleepPID)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return processGone(pid)
}

func (f *stopFixture) waitForExit(t *testing.T) runnerResult {
	t.Helper()
	select {
	case <-f.exited:
		return f.result
	case <-time.After(30 * time.Second):
		t.Fatal("the runner did not exit")
		return runnerResult{}
	}
}

func TestRunnerStop_LetsTheRunningAgentFinishLeavesTheWaitingTicketAndLeavesNoProcess(t *testing.T) {
	// Given a runner of one place whose agent runs one ticket, with a child sleep, while the other waits
	f := startStopFixture(t)

	// When runner stop is run on its folder and, once the runner drains, the agent is let finish
	stopped := make(chan [3]string, 1)
	go func() {
		code, stdout, stderr := runCommand("runner", "stop", "--dir", f.dir)
		stopped <- [3]string{strconv.Itoa(code), stdout, stderr}
	}()
	f.waitForDrain(t)
	if err := os.WriteFile(f.release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result := f.waitForExit(t)

	// Then the running ticket's run ended done, the waiting ticket still waits for its first run, the runner exited 0,
	// runner stop exited 0 saying it stopped, and the agent's child sleep is gone
	if got := workItemState(t, f.base, f.cookie, f.running); got.Status != "done" {
		t.Errorf("%s = %+v, want done", f.running, got)
	}
	if got := workItemState(t, f.base, f.cookie, f.waiting); got.AgentNumber != 0 {
		t.Errorf("%s = %+v, want it still waiting for its first run", f.waiting, got)
	}
	if result.code != 0 {
		t.Errorf("runner start = %d, stderr %q; want 0", result.code, result.stderr)
	}
	select {
	case got := <-stopped:
		if got[0] != "0" || !strings.Contains(got[1], "stopped") {
			t.Errorf("runner stop = %s, stdout %q, stderr %q; want 0 saying the runner stopped", got[0], got[1], got[2])
		}
	case <-time.After(10 * time.Second):
		t.Error("runner stop did not return after the runner exited")
	}
	if !f.sleepGone(t) {
		t.Error("the agent's child sleep outlived the runner")
	}
}

func TestRunnerStart_ASecondInterruptDuringADrainStopsTheAgentAndItsChildren(t *testing.T) {
	// Given a runner of one place whose agent runs one ticket, with a child sleep, and that drains after an interrupt
	f := startStopFixture(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	f.waitForDrain(t)

	// When it is interrupted again
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	result := f.waitForExit(t)

	// Then the runner exited with the agent not done and its child sleep gone
	if result.code != 0 {
		t.Errorf("runner start = %d, stderr %q; want 0", result.code, result.stderr)
	}
	if got := workItemState(t, f.base, f.cookie, f.running); got.Status == "done" {
		t.Errorf("%s = %+v, want the agent stopped before it finished", f.running, got)
	}
	if !f.sleepGone(t) {
		t.Error("the agent's child sleep outlived the runner")
	}
}

func TestRunnerStart_ASecondSIGTERMDuringADrainLetsTheRunningAgentFinish(t *testing.T) {
	// Given a runner of one place whose agent runs one ticket, and that drains after a SIGTERM
	f := startStopFixture(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	f.waitForDrain(t)

	// When it gets a second SIGTERM, and once it logged it, the agent is let finish
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(f.logs.String(), "already stopping"); {
		if time.Now().After(deadline) {
			t.Fatalf("the runner did not log the second SIGTERM; it logged %s", f.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(f.release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result := f.waitForExit(t)

	// Then the runner exited 0 with the running ticket's run done
	if result.code != 0 {
		t.Errorf("runner start = %d, stderr %q; want 0", result.code, result.stderr)
	}
	if got := workItemState(t, f.base, f.cookie, f.running); got.Status != "done" {
		t.Errorf("%s = %+v, want done", f.running, got)
	}
}

func TestRunnerStop_ExitsOneSayingSoOnAFolderWithNoRunner(t *testing.T) {
	// Given a folder no runner runs on
	dir := t.TempDir()

	// When running schematicx runner stop on it
	code, stdout, stderr := runCommand("runner", "stop", "--dir", dir)

	// Then it exits 1 saying no runner runs there
	if code != 1 || !strings.Contains(stderr, "no schematicx runner runs on folder") || stdout != "" {
		t.Errorf("runner stop = %d, stdout %q, stderr %q; want 1 saying no runner runs there", code, stdout, stderr)
	}
}

func TestRunnerStop_EndsTheDrainOfARunnerWhoseKeyTheEngineRefuses(t *testing.T) {
	// Given a runner with no agent, started as runner start is, at a gateway that takes its first announcement and then
	// refuses its key on every call
	t.Setenv(runnerKeyEnv, "the-old-key")
	var announced, taking atomic.Bool
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == runner.ProtocolPath+"announce" && announced.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == runner.ProtocolPath+"jobs/take" {
			taking.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"the runner key is missing or wrong"}`)
	}))
	t.Cleanup(gw.Close)
	caught := make(chan os.Signal, 8)
	signal.Notify(caught, os.Interrupt, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(caught) })
	dir := t.TempDir()
	opts, ok := parseRunnerStart([]string{"--dir", dir, "--gateway", gw.URL, "--name", "laptop"}, io.Discard)
	if !ok {
		t.Fatal("runner start's flags did not parse")
	}
	exited := make(chan runnerResult, 1)
	go func() {
		var errOut bytes.Buffer
		code := runnerStart(opts, &errOut, slog.New(slog.NewTextHandler(&syncBuffer{}, nil)))
		exited <- runnerResult{code: code, stderr: errOut.String()}
	}()
	for deadline := time.Now().Add(10 * time.Second); !taking.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the runner did not ask for a job")
		}
	}

	// When runner stop is run on its folder
	stopped := make(chan [3]string, 1)
	go func() {
		code, stdout, stderr := runCommand("runner", "stop", "--dir", dir)
		stopped <- [3]string{strconv.Itoa(code), stdout, stderr}
	}()

	// Then runner start exits 1 within 10 s naming the key's variable, runner stop exits 0 saying it stopped, and the
	// folder's lock can be taken again
	select {
	case result := <-exited:
		if result.code != 1 || !strings.Contains(result.stderr, runnerKeyEnv) {
			t.Errorf("runner start = %d, stderr %q; want 1 naming %s", result.code, result.stderr, runnerKeyEnv)
		}
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		select {
		case <-exited:
			t.Fatal("runner start did not exit within 10 s of runner stop, only after an interrupt")
		case <-time.After(10 * time.Second):
			t.Fatal("runner start did not exit within 10 s of runner stop, nor of an interrupt after it")
		}
	}
	select {
	case got := <-stopped:
		if got[0] != "0" || !strings.Contains(got[1], "stopped") {
			t.Errorf("runner stop = %s, stdout %q, stderr %q; want 0 saying the runner stopped", got[0], got[1], got[2])
		}
	case <-time.After(10 * time.Second):
		t.Error("runner stop did not return after the runner exited")
	}
	unlock, err := lockFolder(runnerLockPath(dir), "busy")
	if err != nil {
		t.Fatalf("lock the runner's folder again: %v", err)
	}
	unlock()
}

func TestRunnerStart_LeavesTheGatewaysPasswordOutOfTheRefusedKeysMessage(t *testing.T) {
	// Given a gateway that refuses the runner's key, at an address with a user and a password
	t.Setenv(runnerKeyEnv, "the-old-key")
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"the runner key is missing or wrong"}`)
	}))
	t.Cleanup(gw.Close)
	host := strings.TrimPrefix(gw.URL, "http://")
	opts := runnerOptions{dir: t.TempDir(), gateway: "http://operator:hunter2@" + host, name: "laptop", maxAgents: 1}

	// When a runner starts there
	var stderr bytes.Buffer
	code := serveRunner(t.Context(), nil, opts, &stderr, slog.New(slog.DiscardHandler))

	// Then it exits 1 naming the gateway's host and the key's variable, without the password
	got := stderr.String()
	if code != 1 || !strings.Contains(got, host) || !strings.Contains(got, runnerKeyEnv) {
		t.Errorf("runner start = %d, stderr %q; want 1 naming %s and %s", code, got, host, runnerKeyEnv)
	}
	if strings.Contains(got, "hunter2") {
		t.Errorf("stderr %q holds the gateway's password", got)
	}
}
