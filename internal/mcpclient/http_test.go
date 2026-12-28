package mcpclient_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

const (
	testToken     = "tok-s3cr3t-value"
	testSessionID = "session-1"
	testTokenEnv  = "MCPCLIENT_TEST_TOKEN"
)

// httpRequest is what the test HTTP server recorded of a request it got.
type httpRequest struct {
	Method        string
	Authorization string
	SessionID     string
	Version       string
}

// httpServer is a streamable-HTTP MCP server that checks the bearer token and answers with JSON or an event stream.
type httpServer struct {
	sse    bool
	status int
	// hang makes tools/call never answer, until the client gives up on the request.
	hang bool

	mu       sync.Mutex
	requests []httpRequest
}

func (s *httpServer) record() []httpRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]httpRequest(nil), s.requests...)
}

func (s *httpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, httpRequest{
		Method:        msg.Method,
		Authorization: r.Header.Get("Authorization"),
		SessionID:     r.Header.Get("Mcp-Session-Id"),
		Version:       r.Header.Get("MCP-Protocol-Version"),
	})
	s.mu.Unlock()
	if s.status != 0 {
		// Echoes the request's headers, as a careless proxy might.
		http.Error(w, fmt.Sprint(r.Header), s.status)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testToken {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	if msg.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if s.hang && msg.Method == "tools/call" {
		<-r.Context().Done()
		return
	}
	result, rpcErr := answer(msg.Method, msg.Params)
	reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	if rpcErr != nil {
		reply["error"] = rpcErr
	} else {
		reply["result"] = result
	}
	body, err := json.Marshal(reply)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if msg.Method == "initialize" {
		w.Header().Set("Mcp-Session-Id", testSessionID)
	}
	if !s.sse {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, ": comment\n\n")
	_, _ = fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n")
	_, _ = fmt.Fprintf(w, "id: 1\ndata: %s\n\n", body)
}

// startHTTPServer serves s and describes it as a server reached by URL, its token in testTokenEnv.
func startHTTPServer(t *testing.T, s *httpServer, tools ...string) mcpclient.Server {
	t.Helper()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	t.Setenv(testTokenEnv, testToken)
	return mcpclient.Server{Name: "remote", Tools: tools, URL: ts.URL + "/mcp", TokenEnv: testTokenEnv}
}

func TestHTTP_ListsAndCallsTheAllowedTools(t *testing.T) {
	for _, tt := range []struct {
		name string
		sse  bool
	}{{"JSON", false}, {"EventStream", true}} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server reached by URL answering this way, with echo and add allowed
			server := startHTTPServer(t, &httpServer{sse: tt.sse}, "echo", "add")
			client := connect(t, discard(), server)

			// When listing the tools and calling echo
			tools, err := client.Tools(t.Context())
			if err != nil {
				t.Fatalf("tools: %v", err)
			}
			result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"hello"}`))
			if err != nil {
				t.Fatalf("call: %v", err)
			}

			// Then echo and add are listed, and echo answers with the text
			var names []string
			for _, tool := range tools {
				names = append(names, tool.Server+"/"+tool.Name)
			}
			if diff := cmp.Diff([]string{"remote/echo", "remote/add"}, names); diff != "" {
				t.Errorf("tools (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]textContent{{Type: "text", Text: "hello"}}, texts(t, result)); diff != "" {
				t.Errorf("content (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHTTP_RefusesAToolThatIsNotAllowedWithoutSendingIt(t *testing.T) {
	// Given a server reached by URL with only echo allowed
	s := &httpServer{}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))

	// When calling secret
	_, err := client.Call(t.Context(), "remote", "secret", json.RawMessage(`{}`))

	// Then the call is refused, and the server got no tools/call
	if err == nil || !strings.Contains(err.Error(), `"secret"`) {
		t.Errorf("call error = %v, want one naming tool secret", err)
	}
	for _, r := range s.record() {
		if r.Method == "tools/call" {
			t.Errorf("the server got a tools/call")
		}
	}
}

func TestHTTP_SendsTheTokenOnEveryRequestAndTheSessionAfterInitialize(t *testing.T) {
	// Given a server reached by URL with echo allowed
	s := &httpServer{}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))

	// When calling echo
	if _, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`)); err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then every request has the bearer token, and those after initialize the session id and protocol version
	bearer := "Bearer " + testToken
	want := []httpRequest{
		{Method: "initialize", Authorization: bearer},
		{Method: "notifications/initialized", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
		{Method: "tools/list", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
		{Method: "tools/list", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
		{Method: "tools/list", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
		{Method: "tools/list", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
		{Method: "tools/call", Authorization: bearer, SessionID: testSessionID, Version: "2025-06-18"},
	}
	if diff := cmp.Diff(want, s.record()); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
}

func TestHTTP_ARefusedTokenGivesAnErrorNamingTheServerWithoutTheToken(t *testing.T) {
	// Given a server reached by URL that refuses the token, echoing the request's headers, and a logger to a buffer
	var logged lockedBuffer
	log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	server := startHTTPServer(t, &httpServer{status: http.StatusUnauthorized}, "echo")

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), log, []mcpclient.Server{server})

	// Then the error names the server and the status, and neither it nor the log has the token
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"remote"`) || !strings.Contains(err.Error(), "401") {
		t.Errorf("error = %v, want one naming server remote and status 401", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Errorf("error = %v, has the token", err)
	}
	if strings.Contains(logged.String(), testToken) {
		t.Errorf("log = %q, has the token", logged.String())
	}
}

func TestHTTP_ATransportErrorDoesNotCarryCredentialsInTheURL(t *testing.T) {
	// Given a server reached by a URL with a password in it, where nothing listens
	ts := httptest.NewServer(http.NotFoundHandler())
	addr := ts.Listener.Addr().String()
	ts.Close()
	server := mcpclient.Server{Name: "remote", Tools: []string{"*"}, URL: "http://user:" + testToken + "@" + addr + "/mcp"}

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then the error names the server but has neither the password nor the URL
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"remote"`) {
		t.Errorf("error = %v, want one naming server remote", err)
	}
	if strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), "user:") {
		t.Errorf("error = %v, has the URL's credentials", err)
	}
}

func TestHTTP_AnUnsetTokenVariableGivesAnErrorNamingTheServerAndTheVariable(t *testing.T) {
	// Given a server reached by URL whose token variable is empty
	server := startHTTPServer(t, &httpServer{}, "echo")
	t.Setenv(testTokenEnv, "")

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then the error names the server and the variable
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"remote"`) || !strings.Contains(err.Error(), testTokenEnv) {
		t.Errorf("error = %v, want one naming server remote and %s", err, testTokenEnv)
	}
}

func TestHTTP_CloseDuringACallFailsTheCallSayingTheClientClosed(t *testing.T) {
	// Given a call to a server by URL that never answers it
	s := &httpServer{hang: true}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))
	calls := make(chan error, 1)
	go func() {
		_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))
		calls <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !slices.ContainsFunc(s.record(), func(r httpRequest) bool { return r.Method == "tools/call" }) {
		if time.Now().After(deadline) {
			t.Fatal("the server did not receive the call")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// When closing the client
	if err := client.Close(); err != nil {
		t.Errorf("close: %v", err)
	}

	// Then the call fails saying the client closed
	select {
	case err := <-calls:
		if !errors.Is(err, mcpclient.ErrClosed) {
			t.Errorf("call error = %v, want one that is ErrClosed", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return after close")
	}
}
