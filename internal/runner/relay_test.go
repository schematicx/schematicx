package runner_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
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

// freeAddress answers a loopback address at which nothing listens.
func freeAddress(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	// The test servers of other packages listen on 127.0.0.1 and may take a freed port there before the test uses it.
	l, err := lc.Listen(t.Context(), "tcp", "[::1]:0")
	if err != nil {
		l, err = lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// serveAt starts handler listening at addr, closed at the test's end.
func serveAt(t *testing.T, addr string, handler http.Handler) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Errorf("listen at %s: %v", addr, err)
		return
	}
	server := httptest.NewUnstartedServer(handler)
	_ = server.Listener.Close()
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
}

type jsonRPCError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type relayOutcome struct {
	Status int
	Body   string
	Calls  int32
}

func TestRelay_HoldsACallWhileNothingListensAndDeliversItOnceWhenTheEngineStarts(t *testing.T) {
	// Given a turn registered for an engine address at which nothing listens, and an engine that starts there 1 s later
	addr := freeAddress(t)
	var calls atomic.Int32
	engine := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		calls.Add(1)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	})
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), "http://"+addr+"/mcp/tok", 9*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	started := time.AfterFunc(time.Second, func() { serveAt(t, addr, engine) })
	defer started.Stop()

	// When the agent posts a call
	status, body := postMCP(t, local)

	// Then the engine got it exactly once and the agent got the engine's answer
	want := relayOutcome{http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":{}}`, 1}
	if diff := cmp.Diff(want, relayOutcome{status, body, calls.Load()}); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestRelay_DoesNotSendACallAgainThatTheEngineReadAndDroppedAndSaysItMayHaveBeenCarriedOut(t *testing.T) {
	// Given an engine that reads each call and closes the connection without answering
	var calls atomic.Int32
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		calls.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}))
	defer engine.Close()
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), engine.URL+"/mcp/tok", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call
	status, body := postMCP(t, local)

	// Then the engine got it once, and the agent got a JSON-RPC error for its call saying it may have been carried out
	if got := calls.Load(); got != 1 {
		t.Errorf("engine got the call %d times, want once", got)
	}
	var answer jsonRPCError
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("answer %d %q is not JSON-RPC: %v", status, body, err)
	}
	if status != http.StatusOK || answer.JSONRPC != "2.0" || string(answer.ID) != "1" ||
		!strings.Contains(answer.Error.Message, "may have been carried out") {
		t.Errorf("call = %d %q, want 200 with a JSON-RPC error for id 1 that it may have been carried out", status, body)
	}
}

func TestRelay_DoesNotSendACallAgainThatAProxyInFrontOfTheEngineAnswered502(t *testing.T) {
	for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			// Given a proxy in front of the engine that passes each call on, which the engine carries out, and then
			// answers the status, as when the engine dies before its answer
			var carriedOut atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				carriedOut.Add(1)
				w.WriteHeader(status)
			}))
			defer proxy.Close()
			relay := startRelay(t, "")
			local, unregister, err := relay.Register(t.Context(), proxy.URL+"/mcp/tok", 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer unregister()

			// When the agent posts a call
			got, body := postMCP(t, local)

			// Then the call was carried out once, and the agent got a JSON-RPC error that it may have been
			if n := carriedOut.Load(); n != 1 {
				t.Errorf("call carried out %d times, want once", n)
			}
			if got != http.StatusOK || !strings.Contains(body, "may have been carried out") {
				t.Errorf("call = %d %q, want 200 with a JSON-RPC error that it may have been carried out", got, body)
			}
		})
	}
}

func TestRelay_HoldsACallTheStoppingEngineDidNotTakeAndDeliversItOnceWhenTheEngineIsBack(t *testing.T) {
	// Given an engine that answers its first two calls that it is stopping and did not take them, and then carries
	// out each call
	var tries, carriedOut atomic.Int32
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if tries.Add(1) <= 2 {
			w.Header().Set(factory.NotTakenHeader, "stopping")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		carriedOut.Add(1)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer engine.Close()
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), engine.URL+"/mcp/tok", 9*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call
	status, body := postMCP(t, local)

	// Then the engine carried it out once and the agent got the engine's answer
	want := relayOutcome{http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":{}}`, 1}
	if diff := cmp.Diff(want, relayOutcome{status, body, carriedOut.Load()}); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestRelay_AnswersAtTheTimeLimitWhenTheEngineStaysDownAndNeverDeliversTheCall(t *testing.T) {
	// Given a turn with a time limit of 300ms registered for an engine address at which nothing listens
	addr := freeAddress(t)
	relay := startRelay(t, "")
	local, unregister, err := relay.Register(t.Context(), "http://"+addr+"/mcp/tok", 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()

	// When the agent posts a call, and an engine starts at the address once it has been answered
	began := time.Now()
	status, _ := postMCP(t, local)
	took := time.Since(began)
	var calls atomic.Int32
	serveAt(t, addr, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{}}`)
	}))
	again, _ := postMCP(t, local)

	// Then the first call answered 504 at the limit, and the engine got only the second call
	if status != http.StatusGatewayTimeout || took < 300*time.Millisecond || took > 5*time.Second {
		t.Errorf("call = %d after %s, want 504 at the 300ms time limit", status, took)
	}
	if got := calls.Load(); again != http.StatusOK || got != 1 {
		t.Errorf("second call = %d with the engine called %d times, want 200 with one call", again, got)
	}
}

func TestRelay_EndsAHeldCallWhenItsTurnEnds(t *testing.T) {
	// Given a turn without a time limit whose call is held because nothing listens at the engine's address
	relay := startRelay(t, "")
	turn, endTurn := context.WithCancel(t.Context())
	local, unregister, err := relay.Register(turn, "http://"+freeAddress(t)+"/mcp/tok", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unregister()
	answered := make(chan int, 1)
	go func() {
		status, _ := postMCP(t, local)
		answered <- status
	}()

	// When the turn ends
	endTurn()

	// Then the call answers 502
	select {
	case status := <-answered:
		if status != http.StatusBadGateway {
			t.Errorf("call = %d, want 502", status)
		}
	case <-time.After(5 * time.Second):
		t.Error("the held call did not end with its turn")
	}
}

func TestRelay_SaysACallMayHaveBeenCarriedOutWhenTheEngineDoesNotAnswerByTheTurnsTimeLimit(t *testing.T) {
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
	status, body := postMCP(t, local)

	// Then it answers after the time limit, well before the test's own limit, that the call may have been carried out
	var answer jsonRPCError
	_ = json.Unmarshal([]byte(body), &answer)
	if took := time.Since(began); status != http.StatusOK || took < 200*time.Millisecond || took > 5*time.Second ||
		!strings.Contains(answer.Error.Message, "may have been carried out") {
		t.Errorf("call = %d %q after %s, want at the 200ms time limit that it may have been carried out", status, body,
			took)
	}
}

func TestRelay_SaysACallUnderWayMayHaveBeenCarriedOutWhenItsTurnEnds(t *testing.T) {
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
	answered := make(chan string, 1)
	go func() {
		_, body := postMCP(t, local)
		answered <- body
	}()
	<-arrived

	// When the turn ends
	endTurn()

	// Then the call answers that it may have been carried out
	select {
	case body := <-answered:
		var answer jsonRPCError
		_ = json.Unmarshal([]byte(body), &answer)
		if !strings.Contains(answer.Error.Message, "may have been carried out") {
			t.Errorf("call = %q, want that it may have been carried out", body)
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

func TestRelay_ForwardsAnEightMebibyteGitAnswerWholeAfterTheEngineReadsTheRequest(t *testing.T) {
	// Given an engine that reads a whole git-upload-pack request before it answers with 8 MiB of varied bytes
	answer := make([]byte, 8<<20)
	for i := range answer {
		answer[i] = byte(i * 7 % 251)
	}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write(answer)
	}))
	defer engine.Close()
	relay := startRelay(t, engine.URL)

	// When git posts a few hundred KiB of wants and haves to the relay
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		relay.URL()+"/git/acme/widgets.git/git-upload-pack", strings.NewReader(strings.Repeat("0032want 0123456789\n", 20000)))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)

	// Then the whole answer came back
	if err != nil || resp.StatusCode != http.StatusOK || string(got) != string(answer) {
		t.Errorf("answer = %d with %d of %d bytes, err %v; want 200 with the engine's answer whole",
			resp.StatusCode, len(got), len(answer), err)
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

func TestRelay_ForwardsGitToAnEngineNamedByItsAddressAsARequestToLocalhost(t *testing.T) {
	// Given an engine serving git, and a relay that reaches it by its numeric address and port, not by localhost
	var gotHost string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		w.WriteHeader(http.StatusTeapot)
	}))
	defer engine.Close()
	relay := startRelay(t, engine.URL)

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
