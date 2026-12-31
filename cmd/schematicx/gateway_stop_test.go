package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/runner"
)

// holdingEngine is an engine without jobs that keeps each other call open until its caller goes, telling of it on held.
func holdingEngine(t *testing.T) (address string, held <-chan struct{}) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	calls := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.Handle(gatewayjobs.ProtocolPath, gatewayjobs.NewHandler(board, "the-runners-key", slog.New(slog.DiscardHandler)))
	mux.HandleFunc("/", func(_ http.ResponseWriter, r *http.Request) {
		// The server sees its caller go only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		calls <- struct{}{}
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(func() {
		board.Close()
		server.Close()
	})
	return server.URL, calls
}

func TestGatewayStart_StopsWithExitZeroWhileARunnersTakeIsHeldOpen(t *testing.T) {
	// Given a gateway through which a runner's take is held open by the engine
	engine, held := holdingEngine(t)
	gw, stop := startGatewayWith(t, gatewayOptions{dir: gatewayFolder(t, engine, ""), gitHubURL: "http://127.0.0.1:1"},
		slog.New(slog.DiscardHandler))
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gw+runner.ProtocolPath+"jobs/take",
			strings.NewReader("{}"))
		if err != nil {
			t.Error(err)
			return
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-held

	// When the gateway stops
	stopped := make(chan startResult, 1)
	go func() { stopped <- stop() }()

	// Then it exits 0 without waiting for the take, which ended
	select {
	case result := <-stopped:
		if result.code != 0 {
			t.Errorf("gateway start = %d, stderr %q; want 0", result.code, result.stderr)
		}
	case <-time.After(gatewayDrain / 2):
		t.Fatal("the gateway still waits for the held take")
	}
	<-ended
}

func TestGatewayStart_AWriteUnderWayAtItsStopGivesItsOwnAnswerWhileLaterCallsAreNotTaken(t *testing.T) {
	// Given a gateway carrying out the engine's comment, which GitHub holds
	arrived, release := make(chan struct{}), make(chan struct{})
	gitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		select {
		case <-release:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":1}`)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(gitHub.Close)
	e, engine := newStandInEngine(t)
	gw, stop := startGatewayWith(t, gatewayOptions{dir: gatewayFolder(t, engine, ""), gitHubURL: gitHub.URL},
		slog.New(slog.DiscardHandler))
	commented := make(chan error, 1)
	go func() { commented <- e.client.CreateComment(t.Context(), "acme/widgets", 5, "Looks good") }()
	<-arrived

	// When the gateway is told to stop, refuses a call that comes after it, and only then GitHub answers
	stopped := make(chan startResult, 1)
	go func() { stopped <- stop() }()
	waitNotTaken(t, gw+"/mcp/run-token")
	close(release)

	// Then the comment is answered as posted, and the gateway exits 0
	if err := <-commented; err != nil {
		t.Errorf("CreateComment = %v, want nil", err)
	}
	if result := <-stopped; result.code != 0 {
		t.Errorf("gateway start = %d, stderr %q; want 0", result.code, result.stderr)
	}
}

// waitNotTaken posts to url until it answers 503 with factory.NotTakenHeader, failing the test after 10 seconds.
func waitNotTaken(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s = %v, want a 503 while the gateway stops", url, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get(factory.NotTakenHeader) != "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("POST %s = %d after 10s, want 503 with %s", url, resp.StatusCode, factory.NotTakenHeader)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestGatewayStart_AnAgentsCallReachesAnEngineItKnowsByAHostName(t *testing.T) {
	// Given the engine alone, and a gateway whose gateway.yaml names it engine.internal
	_, _, _, opts := runHome(t)
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly = true
	engine, stopEngine := startWithOptions(t, opts)
	u, err := url.Parse(engine)
	if err != nil {
		t.Fatal(err)
	}
	var d net.Dialer
	gw, _ := startGatewayWith(t, gatewayOptions{
		dir: gatewayFolder(t, "http://engine.internal:"+u.Port(), ""), gitHubURL: opts.github.GitHubURL,
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr == "engine.internal:"+u.Port() {
				addr = u.Host
			}
			return d.DialContext(ctx, network, addr)
		},
	}, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { stopEngine() })
	waitForApp(t, engine)

	// When an agent calls an MCP endpoint of no run through the gateway
	status := postTo(t, gw+"/mcp/no-such-token", "")

	// Then the engine looked the token up, answering 404, and did not refuse the host with 403
	if status != http.StatusNotFound {
		t.Errorf("POST /mcp/no-such-token through the gateway = %d, want 404", status)
	}
}

func TestEngineStart_AnswersItsAppNotTakenAtOnceWhileNoGatewayAnnouncedItself(t *testing.T) {
	// Given the engine alone without a gateway
	_, _, _, opts := runHome(t)
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly = true
	engine, _ := startWithOptions(t, opts)

	// When the page is opened
	status, body := httpGet(t, engine+"/")

	// Then it answers 503 saying what it waits for
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "schematicx gateway start") {
		t.Errorf("GET / = %d %q, want 503 naming schematicx gateway start", status, body)
	}
}

func TestEngineStart_StopsWhileTheEndOfARunsGrantWaitsForAGatewayThatIsAway(t *testing.T) {
	// Given an engine whose runner ran M-1's agent, a gateway and a runner that then went away, and the end of the run's
	// grant, sent once its job's lease ran out, that the next gateway took and never answers
	_, clone, _, opts := runHome(t)
	started := filepath.Join(t.TempDir(), "started")
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'\nexec sleep 300")
	t.Setenv(runnerKeyEnv, "the-runners-key")
	opts.engineOnly, opts.jobLease, opts.gatewayWait = true, 2*time.Second, 100*time.Millisecond
	engine, stopEngine := startWithOptions(t, opts)
	gw, stopGateway := startGatewayWith(t, gatewayOptions{
		dir: gatewayFolder(t, engine, ""), gitHubURL: opts.github.GitHubURL,
		gitHubGitURL: func(repo config.Repo) string { return homeOrigins(t, opts.home)[strings.ToLower(repo.GitHub)] },
	}, slog.New(slog.DiscardHandler))
	waitForApp(t, engine)
	dir := t.TempDir()
	placeClone(t, gitOutput(t, clone, "remote", "get-url", "origin"), dir)
	stopRunner := startRunner(t, "--dir", dir, "--gateway", gw, "--name", "laptop")
	waitForFile(t, started)
	stopGateway()
	stopRunner()
	next := &gatewayjobs.Taker{BaseURL: engine, Key: "the-runners-key"}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for order := ""; !strings.HasPrefix(order, "end "); {
		job, ok, err := next.Take(ctx)
		if err != nil || !ok {
			t.Fatalf("Take = %v, %v before the end of the run's grant came", ok, err)
		}
		order = job.Header.Get(gatewayjobs.OrderHeader)
	}

	// When the engine is stopped
	stopped := make(chan startResult, 1)
	go func() { stopped <- stopEngine() }()

	// Then it exits 0 by itself
	select {
	case result := <-stopped:
		if result.code != 0 {
			t.Errorf("engine start = %d, stderr %q; want 0", result.code, result.stderr)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the engine still runs 20s after its stop")
	}
}
