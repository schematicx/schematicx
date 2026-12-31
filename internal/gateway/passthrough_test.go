package gateway_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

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

// throughTo serves PassThrough of /runner/v1/ and /mcp/ to the stand-in engine handler.
func throughTo(t *testing.T, engine http.Handler) *httptest.Server {
	t.Helper()
	engineServer := httptest.NewServer(engine)
	t.Cleanup(engineServer.Close)
	engineURL, err := url.Parse(engineServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	through := httptest.NewServer(gateway.PassThrough(engineURL, []string{"/runner/v1/", "/mcp/"},
		engineServer.Client().Transport, slog.New(slog.DiscardHandler)))
	t.Cleanup(through.Close)
	return through
}

func TestPassThrough_PassesAnEightMebibyteAnswerOnWhole(t *testing.T) {
	// Given an engine answering 8 MiB of varied bytes
	answer := make([]byte, 8<<20)
	for i := range answer {
		answer[i] = byte(i * 7 % 251)
	}
	through := throughTo(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(answer) }))

	// When a runner's call is passed through
	status, got := sendThrough(t, through.URL, http.MethodPost, "/runner/v1/take", "Bearer runner", "{}")

	// Then the whole answer arrives unchanged
	if status != http.StatusOK || !bytes.Equal([]byte(got), answer) {
		t.Errorf("answer = %d with %d bytes, want 200 with the %d bytes the engine wrote", status, len(got), len(answer))
	}
}

func TestPassThrough_PassesABodyAndItsAnswerOnWholeWhenTheAnswerStartsFirst(t *testing.T) {
	// Given an engine that starts its answer at a body's first byte and ends it with how many bytes came in all
	through := throughTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).EnableFullDuplex()
		_, _ = io.ReadFull(r.Body, make([]byte, 1))
		_, _ = io.WriteString(w, "started\n")
		_ = http.NewResponseController(w).Flush()
		rest, _ := io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, strconv.FormatInt(1+rest, 10))
	}))
	// Under 256 KiB, as the server takes no larger body from a handler that answers.
	const size = 64 << 10
	body, send := io.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// The client waits for its read of the body even past its deadline.
	context.AfterFunc(ctx, func() { _ = send.CloseWithError(ctx.Err()) })
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, through.URL+"/runner/v1/take", body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = size
	go func() { _, _ = send.Write(make([]byte, size/2)) }()

	// When a runner sends the second half of its body only once the answer has started
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	go func() {
		_, _ = send.Write(make([]byte, size/2))
		_ = send.Close()
	}()
	got, err := io.ReadAll(resp.Body)

	// Then the whole body reached the engine and its whole answer came back
	if want := "started\n" + strconv.Itoa(size); err != nil || string(got) != want {
		t.Errorf("answer = %q, %v, want %q", got, err, want)
	}
}

func TestPassThrough_PassesAnEightMebibyteAnswerOnWholeWhenTheEngineReadsTheRequestFirst(t *testing.T) {
	// Given an engine that reads a request of 512 KiB whole before it answers 8 MiB of varied bytes
	request := strings.Repeat("r", 512<<10)
	answer := make([]byte, 8<<20)
	for i := range answer {
		answer[i] = byte(i * 7 % 251)
	}
	through := throughTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write(answer)
	}))

	// When a runner's call with that request is passed through
	status, got := sendThrough(t, through.URL, http.MethodPost, "/runner/v1/take", "Bearer runner", request)

	// Then the whole answer arrives unchanged
	if status != http.StatusOK || !bytes.Equal([]byte(got), answer) {
		t.Errorf("answer = %d with %d bytes, want 200 with the %d bytes the engine wrote", status, len(got), len(answer))
	}
}

func TestPassThrough_PassesAHeldAnswersFirstChunkOnBeforeItsLast(t *testing.T) {
	// Given an engine that writes a first chunk of an answer of known length and holds the last until told
	release := make(chan struct{})
	through := throughTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// With a known length the proxy would otherwise buffer the answer, as it streams only answers of unknown length.
		w.Header().Set("Content-Length", strconv.Itoa(len("first\nlast\n")))
		_, _ = io.WriteString(w, "first\n")
		_ = http.NewResponseController(w).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "last\n")
	}))
	// A deadline turns an answer collected whole, which never comes while the engine holds, into a failure.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, through.URL+"/mcp/run-token", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}

	// When an agent's call is passed through and the first line of its answer read
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	reader := bufio.NewReader(resp.Body)
	first, err := reader.ReadString('\n')

	// Then the first chunk arrived while the engine still held the last, which follows once it is released
	if err != nil || first != "first\n" {
		t.Fatalf("first chunk = %q, %v; want %q", first, err, "first\n")
	}
	close(release)
	rest, _ := io.ReadAll(reader)
	if string(rest) != "last\n" {
		t.Errorf("rest = %q, want %q", rest, "last\n")
	}
}

func TestPassThrough_AnswersBadGatewayWithoutNotTakenWhenTheEngineDropsTheConnectionAfterTheRequest(t *testing.T) {
	// Given an engine that reads a whole request and then drops its connection without answering
	reached := make(chan string, 1)
	through := throughTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reached <- string(body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))

	// When an agent's MCP call is passed through
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, through.URL+"/mcp/run-token",
		strings.NewReader(`{"id":1}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then the call reached the engine, and the answer is 502 without saying it was not taken
	if got := <-reached; got != `{"id":1}` {
		t.Errorf("the engine got %q, want the call", got)
	}
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(factory.NotTakenHeader) != "" {
		t.Errorf("POST /mcp/run-token = %d with %s %q, want 502 without it", resp.StatusCode, factory.NotTakenHeader,
			resp.Header.Get(factory.NotTakenHeader))
	}
}
