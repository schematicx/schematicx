package runner_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/runner"
)

// startRelay starts a relay forwarding git to engine, stopped at the test's end.
func startRelay(t *testing.T, engine string) *runner.Relay {
	t.Helper()
	relay := &runner.Relay{Engine: engine}
	if err := relay.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relay.Stop)
	return relay
}

// postMCP posts a JSON-RPC body to url and answers the status and body, failing the test after 10 seconds.
func postMCP(t *testing.T, url string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestRelay_ForwardsAnMCPCallToTheTurnsEndpointAndAnswersWithItsAnswer(t *testing.T) {
	// Given an engine whose run's endpoint answers a call, and a relay with the turn registered
	var gotPath, gotBody string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotPath, gotBody = r.URL.Path, string(body)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer engine.Close()
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), engine.URL+"/mcp/the-runs-token", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call to its local endpoint
	status, body := postMCP(t, local)

	// Then the engine got it at the run's endpoint, the agent got the engine's answer, and the local endpoint names
	// only the relay
	if gotPath != "/mcp/the-runs-token" || gotBody != `{"jsonrpc":"2.0","id":1}` {
		t.Errorf("engine got %q %q, want the call at /mcp/the-runs-token", gotPath, gotBody)
	}
	if status != http.StatusOK || body != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Errorf("call = %d %q, want 200 with the engine's answer", status, body)
	}
	if !strings.HasPrefix(local, relay.URL()+"/mcp/") || strings.Contains(local, "the-runs-token") {
		t.Errorf("local endpoint = %q, want one under the relay's %s naming nothing of the engine's", local,
			relay.URL())
	}
}

func TestRelay_AnswersAnErrorAtOnceWhenTheEnginesServerIsClosed(t *testing.T) {
	// Given a turn registered on a relay for an engine whose server is closed
	engine := httptest.NewServer(http.NotFoundHandler())
	engine.Close()
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), engine.URL+"/mcp/tok", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call
	began := time.Now()
	status, _ := postMCP(t, local)

	// Then it answers 502 within a second
	if took := time.Since(began); status != http.StatusBadGateway || took > time.Second {
		t.Errorf("call = %d after %s, want 502 within a second", status, took)
	}
}

func TestRelay_EndsACallToAnEngineThatNeverAnswersAtTheTurnsTimeLimit(t *testing.T) {
	// Given a turn with a time limit of 200ms registered for an engine that never answers
	release := make(chan struct{})
	engine := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer engine.Close()
	defer close(release)
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), engine.URL+"/mcp/tok", 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call
	began := time.Now()
	status, _ := postMCP(t, local)

	// Then it answers 504 after the time limit and well before the test's own limit
	if took := time.Since(began); status != http.StatusGatewayTimeout || took < 200*time.Millisecond ||
		took > 5*time.Second {
		t.Errorf("call = %d after %s, want 504 at the 200ms time limit", status, took)
	}
}

func TestRelay_EndsACallWhenItsTurnEnds(t *testing.T) {
	// Given a turn without a time limit registered for an engine that never answers, and a call under way
	release := make(chan struct{})
	arrived := make(chan struct{}, 1)
	engine := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		arrived <- struct{}{}
		<-release
	}))
	defer engine.Close()
	defer close(release)
	relay := startRelay(t, "")
	turn, endTurn := context.WithCancel(t.Context())
	local, unregister, err := relay.Register(turn, engine.URL+"/mcp/tok", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	answered := make(chan int, 1)
	go func() {
		status, _ := postMCP(t, local)
		answered <- status
	}()
	<-arrived

	// When the turn ends
	endTurn()

	// Then the call answers 502
	select {
	case status := <-answered:
		if status != http.StatusBadGateway {
			t.Errorf("call = %d, want 502", status)
		}
	case <-time.After(5 * time.Second):
		t.Error("the call did not end with its turn")
	}
}

func TestRelay_ForwardsGitToTheEngineWithTheCallersAuthorizationOnly(t *testing.T) {
	// Given an engine serving git and a relay forwarding git to it
	var gotPath, gotQuery, gotAuth string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotAuth = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization")
		w.WriteHeader(http.StatusTeapot)
	}))
	defer engine.Close()
	relay := startRelay(t, engine.URL)

	// When git asks the relay for acme/widgets' refs with the run's key
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		relay.URL()+"/git/acme/widgets.git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer the-runs-key")
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then the engine got the same request with the run's key, and its answer came back
	if gotPath != "/git/acme/widgets.git/info/refs" || gotQuery != "service=git-upload-pack" ||
		gotAuth != "Bearer the-runs-key" || resp.StatusCode != http.StatusTeapot {
		t.Errorf("engine got %q ?%q with %q, answered %d; want the request with the run's key, answered 418",
			gotPath, gotQuery, gotAuth, resp.StatusCode)
	}
}

func TestRelay_ForwardsAnMCPCallToTheEngineItWasGivenWhateverHostTheTurnsURLNames(t *testing.T) {
	// Given a relay for an engine, and a turn whose MCP URL names a host other than the engine's address
	var gotPath string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer engine.Close()
	relay := startRelay(t, engine.URL)
	local, unregister, err := relay.Register(t.Context(), "http://engine.invalid:9/mcp/the-runs-token", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call to its local endpoint
	status, _ := postMCP(t, local)

	// Then the engine at the relay's address got it at the run's endpoint
	if status != http.StatusOK || gotPath != "/mcp/the-runs-token" {
		t.Errorf("call = %d, engine got %q; want 200 with the call at /mcp/the-runs-token", status, gotPath)
	}
}

func TestRelay_ForwardsGitToAnEngineNamedByAnotherHostAsARequestToLocalhost(t *testing.T) {
	// Given an engine serving git, and a relay that reaches it by a host name that is not a loopback name
	var gotHost string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		w.WriteHeader(http.StatusTeapot)
	}))
	defer engine.Close()
	relay := startRelay(t, strings.Replace(engine.URL, "127.0.0.1", "0.0.0.0", 1))

	// When git asks the relay for acme/widgets' refs
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		relay.URL()+"/git/acme/widgets.git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then the engine got it as a request to localhost, which the gateway behind it answers
	if resp.StatusCode != http.StatusTeapot || gotHost != "localhost" {
		t.Errorf("engine got Host %q, answered %d; want localhost, answered 418", gotHost, resp.StatusCode)
	}
}
