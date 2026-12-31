package gateway_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

// recordingEngine is a stand-in engine keeping each request's method, path, Authorization and body.
type recordingEngine struct {
	mu       sync.Mutex
	requests []string
}

func (e *recordingEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.requests = append(e.requests, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization")+" "+string(body))
	e.mu.Unlock()
	_, _ = io.WriteString(w, "from the engine")
}

func (e *recordingEngine) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.requests...)
}

// passingThrough serves PassThrough to a recording engine for prefixes.
func passingThrough(t *testing.T, prefixes ...string) (*httptest.Server, *recordingEngine) {
	t.Helper()
	engine := &recordingEngine{}
	engineServer := httptest.NewServer(engine)
	t.Cleanup(engineServer.Close)
	engineURL, err := url.Parse(engineServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	through := httptest.NewServer(gateway.PassThrough(engineURL, prefixes, engineServer.Client().Transport,
		slog.New(slog.DiscardHandler)))
	t.Cleanup(through.Close)
	return through, engine
}

func sendThrough(t *testing.T, base, method, path, authorization, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestPassThrough_PassesARequestUnderAPrefixOnWithItsAuthorizationAndBody(t *testing.T) {
	// Given a pass-through of /runner/v1/ and /mcp/ to an engine recording its requests
	through, engine := passingThrough(t, "/runner/v1/", "/mcp/")

	// When a runner announces and an agent calls an MCP endpoint through it, each with its own key
	announced, answer := sendThrough(t, through.URL, http.MethodPost, "/runner/v1/announce?x=1", "Bearer runner",
		`{"holder":"laptop"}`)
	called, _ := sendThrough(t, through.URL, http.MethodPost, "/mcp/runs/3", "Bearer run-3", `{"id":1}`)

	// Then both reached the engine with their paths, queries, keys and bodies unchanged, and its answer came back
	if announced != http.StatusOK || called != http.StatusOK || answer != "from the engine" {
		t.Errorf("answers = %d %q and %d, want 200 with the engine's answer twice", announced, answer, called)
	}
	want := []string{
		`POST /runner/v1/announce?x=1 Bearer runner {"holder":"laptop"}`,
		`POST /mcp/runs/3 Bearer run-3 {"id":1}`,
	}
	if got := engine.got(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the engine got %q, want %q", got, want)
	}
}

func TestPassThrough_AnswersNotFoundWithoutReachingTheEngineOutsideItsPrefixes(t *testing.T) {
	// Given a pass-through of every path to an engine recording its requests
	through, engine := passingThrough(t, "/runner/v1/", "/mcp/", "/")

	// When asking it for the gateway's API, the board of gateway jobs, a path leaving a prefix by a dot segment
	statuses := map[string]int{}
	for _, path := range []string{
		"/gateway/v1/login", gatewayjobs.ProtocolPath + "take", "/runner/v1/../gateway/v1/login",
	} {
		statuses[path], _ = sendThrough(t, through.URL, http.MethodPost, path, "Bearer k", "{}")
	}

	// Then each answers 404 and none reached the engine
	for path, status := range statuses {
		if status != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", path, status)
		}
	}
	if got := engine.got(); len(got) != 0 {
		t.Errorf("the engine got %q, want nothing", got)
	}
}

func TestPassThrough_AnswersNotFoundForAPathUnderNoPrefix(t *testing.T) {
	// Given a pass-through of /runner/v1/ and /mcp/ to an engine recording its requests
	through, engine := passingThrough(t, "/runner/v1/", "/mcp/")

	// When asking it for the engine's app API
	status, _ := sendThrough(t, through.URL, http.MethodGet, "/api/work-items", "", "")

	// Then it answers 404 and nothing reached the engine
	if status != http.StatusNotFound || len(engine.got()) != 0 {
		t.Errorf("GET /api/work-items = %d with the engine getting %q, want 404 and nothing", status, engine.got())
	}
}

func TestPassThrough_AnswersThatNothingWasTakenWhileTheEngineCannotBeReached(t *testing.T) {
	// Given a pass-through of /mcp/ to an engine address nothing listens on
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	engineURL := &url.URL{Scheme: "http", Host: listener.Addr().String()}
	_ = listener.Close()
	through := httptest.NewServer(gateway.PassThrough(engineURL, []string{"/mcp/"}, http.DefaultTransport,
		slog.New(slog.DiscardHandler)))
	t.Cleanup(through.Close)

	// When an agent's MCP call comes
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, through.URL+"/mcp/run", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it answers 503 saying the call was not taken, so it is safe to send again
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get(factory.NotTakenHeader) == "" {
		t.Errorf("POST /mcp/run = %d with %s %q, want 503 with it set", resp.StatusCode, factory.NotTakenHeader,
			resp.Header.Get(factory.NotTakenHeader))
	}
}
