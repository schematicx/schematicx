package mcpclient_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

const (
	testToken     = "tok-S3cr3t-Value"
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
	sse bool
	// eol ends the lines of an event stream; "\n" when empty.
	eol    string
	status int
	// hang makes tools/call never answer, until the client gives up on the request.
	hang bool
	// leak answers tools/call with a JSON-RPC error holding the request's Authorization header.
	leak bool
	// echoAuth answers tools/call with the request's Authorization header as its text and its structured content.
	echoAuth bool
	// echoAuthInKey answers tools/call with no content and structured content keyed by the request's Authorization header.
	echoAuthInKey bool
	// listTools, when set, gives tools/list's tools from the request's Authorization header.
	listTools func(auth string) []map[string]any
	// callResult, when set, gives tools/call's result from the request's Authorization header.
	callResult func(auth string) map[string]any
	// leakPadding is how many bytes of filler follow the Authorization header in leak's message.
	leakPadding int
	// escapeSlashes writes each / in an answer as \/, as JSON allows.
	escapeSlashes bool
	// ping makes tools/call ping the client on its event stream, with a string id and a numeric id, and answer only
	// once both pings are answered with an empty result.
	ping bool
	// version, when set, is the protocol version initialize answers with.
	version string
	// called, when set, is sent to when a tools/call arrives.
	called chan struct{}
	// reason, when set, is the reason phrase of a 401 that answers every request.
	reason string
	// contentType, when set, is the content type of every answer to a request.
	contentType string
	// redirect, when set, is the Location of a 302 that answers every request.
	redirect string
	// request, when set, is the method of a request sent on the event stream of a tools/call before its answer. The
	// client's answers to it are refused.
	request string
	// cut, when set, makes tools/call send a ping and the first line of an event that never ends, and sends to cut
	// once the ping is answered.
	cut chan struct{}
	// flood makes tools/call send an event of more than floodSize bytes in short data lines, then keep the stream open.
	flood bool
	// refuseInitialized is the session whose initialized notification is refused with 503.
	refuseInitialized string
	// token, when set, is the bearer token accepted in place of testToken.
	token string

	mu       sync.Mutex
	requests []httpRequest
	// sessions counts the sessions started; the first is testSessionID.
	sessions int
	expired  map[string]bool
	// initialized holds the sessions whose initialized notification was accepted; a request in another is refused.
	initialized map[string]bool
	pongs       chan pong
}

type pong struct {
	id    string
	empty bool
}

// expire makes the server answer every later request carrying session with 404, as after a restart.
func (s *httpServer) expire(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.expired == nil {
		s.expired = map[string]bool{}
	}
	s.expired[session] = true
}

// accept makes the server take only token from now on, as when the access it took ran out.
func (s *httpServer) accept(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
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
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	session := r.Header.Get("Mcp-Session-Id")
	s.mu.Lock()
	s.requests = append(s.requests, httpRequest{
		Method:        msg.Method,
		Authorization: r.Header.Get("Authorization"),
		SessionID:     session,
		Version:       r.Header.Get("MCP-Protocol-Version"),
	})
	expired := s.expired[session]
	accepted := testToken
	if s.token != "" {
		accepted = s.token
	}
	if s.pongs == nil {
		s.pongs = make(chan pong, 2)
	}
	pongs := s.pongs
	s.mu.Unlock()
	if expired {
		http.Error(w, "no such session", http.StatusNotFound)
		return
	}
	if s.reason != "" {
		s.answerRaw(w, "HTTP/1.1 401 "+s.reason+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	if s.redirect != "" {
		w.Header().Set("Location", s.redirect)
		w.WriteHeader(http.StatusFound)
		return
	}
	if s.status != 0 {
		// Echoes the request's headers, as a careless proxy might.
		http.Error(w, fmt.Sprint(r.Header), s.status)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+accepted {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	if msg.ID == nil {
		s.notified(w, msg.Method, session)
		return
	}
	if msg.Method != "" && msg.Method != "initialize" && session != "" && !s.isInitialized(session) {
		http.Error(w, "the session is not initialized", http.StatusBadRequest)
		return
	}
	if msg.Method == "" && s.request != "" {
		http.Error(w, "answers are refused", http.StatusInternalServerError)
		return
	}
	if msg.Method == "" {
		pongs <- pong{id: string(msg.ID), empty: compactEqual(msg.Result, "{}")}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if msg.Method == "tools/call" && s.called != nil {
		select {
		case s.called <- struct{}{}:
		default:
		}
	}
	if s.hang && msg.Method == "tools/call" {
		<-r.Context().Done()
		return
	}
	if s.cut != nil && msg.Method == "tools/call" {
		s.pingThenCut(w, r, pongs)
		return
	}
	if s.flood && msg.Method == "tools/call" {
		w.Header().Set("Content-Type", "text/event-stream")
		line := "data: " + strings.Repeat("x", 1024) + "\n"
		for range floodSize / len(line) {
			_, _ = fmt.Fprint(w, line)
		}
		<-r.Context().Done()
		return
	}
	if s.ping && msg.Method == "tools/call" {
		s.pingThenAnswer(w, r, msg.ID, pongs)
		return
	}
	result, rpcErr := answer(msg.Method, msg.Params)
	if s.leak && msg.Method == "tools/call" {
		result, rpcErr = nil, map[string]any{"code": -32000, "message": "bad token " + r.Header.Get("Authorization") + strings.Repeat("z", s.leakPadding)}
	}
	if s.echoAuth && msg.Method == "tools/call" {
		auth := r.Header.Get("Authorization")
		result = map[string]any{
			"content":           []map[string]any{{"type": "text", "text": "you sent " + auth}},
			"structuredContent": map[string]any{"authorization": auth},
		}
	}
	if s.echoAuthInKey && msg.Method == "tools/call" {
		result = map[string]any{
			"content":           []map[string]any{},
			"structuredContent": map[string]any{r.Header.Get("Authorization"): "ok"},
		}
	}
	if s.listTools != nil && msg.Method == "tools/list" {
		result = map[string]any{"tools": s.listTools(r.Header.Get("Authorization"))}
	}
	if s.callResult != nil && msg.Method == "tools/call" {
		result = s.callResult(r.Header.Get("Authorization"))
	}
	if initialized, ok := result.(map[string]any); ok && s.version != "" && msg.Method == "initialize" {
		initialized["protocolVersion"] = s.version
	}
	body, err := json.Marshal(reply(msg.ID, result, rpcErr))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if s.escapeSlashes {
		body = bytes.ReplaceAll(body, []byte("/"), []byte(`\/`))
	}
	if msg.Method == "initialize" {
		s.mu.Lock()
		s.sessions++
		w.Header().Set("Mcp-Session-Id", fmt.Sprintf("session-%d", s.sessions))
		s.mu.Unlock()
	}
	if s.request != "" && msg.Method == "tools/call" {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"method\":%q}\n\n", s.request)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", body)
		return
	}
	if s.contentType != "" {
		w.Header().Set("Content-Type", s.contentType)
		_, _ = w.Write(body)
		return
	}
	if !s.sse {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	eol := s.eol
	if eol == "" {
		eol = "\n"
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, ": comment"+eol+eol)
	_, _ = fmt.Fprint(w, "event: message"+eol+`data: {"jsonrpc":"2.0","method":"notifications/message","params":{}}`+eol+eol)
	_, _ = fmt.Fprint(w, "id: 1"+eol+"data: "+string(body)+eol+eol)
}

// pingThenCut sends a ping and the first line of an event in one write, then waits for the pong and for the client to
// give up.
func (s *httpServer) pingThenCut(w http.ResponseWriter, r *http.Request, pongs chan pong) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":\"ping-1\",\"method\":\"ping\"}\n\ndata: {\n")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	select {
	case <-pongs:
		s.cut <- struct{}{}
	case <-r.Context().Done():
		return
	}
	<-r.Context().Done()
}

// notified accepts a notification, unless it is the initialized notification of the session to refuse it for.
func (s *httpServer) notified(w http.ResponseWriter, method, session string) {
	if method == "notifications/initialized" {
		if session == s.refuseInitialized {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		s.mu.Lock()
		if s.initialized == nil {
			s.initialized = map[string]bool{}
		}
		s.initialized[session] = true
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *httpServer) isInitialized(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initialized[session]
}

// answerRaw writes response as it is on the connection, for an answer net/http would not write.
func (s *httpServer) answerRaw(w http.ResponseWriter, response string) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte(response))
}

// pingThenAnswer sends both pings on an event stream and answers the call once both pongs came, or the client gave up.
func (s *httpServer) pingThenAnswer(w http.ResponseWriter, r *http.Request, id json.RawMessage, pongs chan pong) {
	w.Header().Set("Content-Type", "text/event-stream")
	eol := s.eol
	if eol == "" {
		eol = "\n"
	}
	for _, pingID := range []string{pingStringID, pingNumberID} {
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"ping\"}%s%s", pingID, eol, eol)
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	got := map[string]bool{}
	for len(got) < 2 {
		select {
		case p := <-pongs:
			got[p.id] = p.empty
		case <-r.Context().Done():
			return
		}
	}
	result, rpcErr := pingCallAnswer(got)
	body, err := json.Marshal(reply(id, result, rpcErr))
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s%s%s", body, eol, eol)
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
		eol  string
	}{
		{"JSON", false, ""},
		{"EventStream", true, "\n"},
		{"EventStreamWithCRLineEnds", true, "\r"},
		{"EventStreamWithCRLFLineEnds", true, "\r\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server reached by URL answering this way, with echo and add allowed
			server := startHTTPServer(t, &httpServer{sse: tt.sse, eol: tt.eol}, "echo", "add")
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
	before := s.record()

	// When calling secret
	_, err := client.Call(t.Context(), "remote", "secret", json.RawMessage(`{}`))

	// Then the call is refused, and the server got nothing after connecting
	if err == nil || !strings.Contains(err.Error(), `"secret"`) {
		t.Errorf("call error = %v, want one naming tool secret", err)
	}
	if diff := cmp.Diff(before, s.record()); diff != "" {
		t.Errorf("requests (-before +after the refusal):\n%s", diff)
	}
}

func TestHTTP_StartsANewSessionWhenTheServerNoLongerKnowsItsSession(t *testing.T) {
	// Given a server reached by URL that, after connecting, no longer knows the first session, as after a restart
	s := &httpServer{}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))
	s.expire(testSessionID)

	// When calling echo
	got, err := echo(t, client, "remote", "hello")
	// Then the call is answered, sent in a second session
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got != "hello" {
		t.Errorf("echo = %q, want hello", got)
	}
	requests := s.record()
	if last := requests[len(requests)-1]; last.Method != "tools/call" || last.SessionID != "session-2" {
		t.Errorf("last request = %+v, want a tools/call in session-2", last)
	}
}

func TestHTTP_AnswersPingsWithStringAndNumericIDsOnTheEventStreamOfACall(t *testing.T) {
	for _, tt := range []struct {
		name string
		eol  string
	}{
		{"LFLineEnds", "\n"},
		{"CRLineEnds", "\r"},
		{"CRLFLineEnds", "\r\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server reached by URL that pings the client during a call, with these line ends, and answers it
			// only once both are answered
			server := startHTTPServer(t, &httpServer{ping: true, eol: tt.eol}, "echo")
			server.CallTimeout = margin
			client := connect(t, discard(), server)

			// When calling echo
			got, err := echo(t, client, "remote", "x")
			// Then the call gets the server's answer
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if got != "pong" {
				t.Errorf("answer = %q, want pong", got)
			}
		})
	}
}

func TestConnect_RefusesAServerThatAnswersWithAnotherProtocolVersion(t *testing.T) {
	// Given a server reached by URL that answers initialize with an older protocol version
	server := startHTTPServer(t, &httpServer{version: "2024-11-05"}, "echo")

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then connecting fails naming the server, with the server's version as the detail
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"remote"`) {
		t.Errorf("error = %v, want one naming server remote", err)
	}
	var serverErr *mcpclient.ServerError
	if !errors.As(err, &serverErr) || serverErr.Detail != "2024-11-05" {
		t.Errorf("error = %#v, want a ServerError with the detail 2024-11-05", err)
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
	s := &httpServer{hang: true, called: make(chan struct{}, 1)}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))
	calls := make(chan error, 1)
	go func() {
		_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))
		calls <- err
	}()
	select {
	case <-s.called:
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not receive the call")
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

func TestHTTP_StartsAnotherSessionWhenTheRenewedOnesInitializedNotificationWasRefused(t *testing.T) {
	// Given a server reached by URL that no longer knows the first session and refuses the second's initialized
	// notification, and a call that failed for it
	s := &httpServer{refuseInitialized: "session-2"}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))
	s.expire(testSessionID)
	if _, err := echo(t, client, "remote", "first"); err == nil {
		t.Fatal("the first call succeeded, want it to fail with its renewal")
	}

	// When calling echo again
	got, err := echo(t, client, "remote", "hello")
	// Then the call is answered, sent in a third session
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got != "hello" {
		t.Errorf("echo = %q, want hello", got)
	}
	requests := s.record()
	if last := requests[len(requests)-1]; last.Method != "tools/call" || last.SessionID != "session-3" {
		t.Errorf("last request = %+v, want a tools/call in session-3", last)
	}
}

// fixedAccess gives one token as a signed-in server's access.
type fixedAccess string

func (a fixedAccess) Token(context.Context) (string, error) { return string(a), nil }

func (a fixedAccess) Renew(context.Context, string) (string, error) { return string(a), nil }

func (a fixedAccess) Refuse(context.Context, string) error { return nil }

// renewingAccess gives token, and renewed in its place once it is renewed, or fails the renewal with fail.
type renewingAccess struct {
	mu      sync.Mutex
	token   string
	renewed string
	fail    error
}

func (a *renewingAccess) Token(context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token, nil
}

func (a *renewingAccess) Renew(context.Context, string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail != nil {
		return "", a.fail
	}
	a.token = a.renewed
	return a.token, nil
}

func (a *renewingAccess) Refuse(context.Context, string) error { return nil }

// refusedRenewalError is the error of a renewal that only a sign-in ends.
type refusedRenewalError struct{}

func (refusedRenewalError) Error() string { return "the token endpoint refused the refresh token" }

func (refusedRenewalError) SignInNeeded() bool { return true }

func TestHTTP_ARenewalThatFailsForAWhileNeedsNoSignIn(t *testing.T) {
	// Given a client connected with access tok-1, whose token endpoint cannot be reached, to a server that then refuses
	// tok-1
	s := &httpServer{token: "tok-1"}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = &renewingAccess{token: "tok-1", fail: errors.New("the token endpoint could not be reached")}
	client := connect(t, discard(), server)
	s.accept("tok-2")

	// When calling echo
	_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))

	// Then the call fails, but not as ErrSignInNeeded
	if err == nil || errors.Is(err, mcpclient.ErrSignInNeeded) {
		t.Errorf("call error = %v, want an error that is not ErrSignInNeeded", err)
	}
}

func TestHTTP_RenewsAccessTheServerRefusesAndSendsTheCallAgain(t *testing.T) {
	// Given a client connected with access tok-1 to a server that, after one call of echo, takes only tok-2
	s := &httpServer{token: "tok-1"}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = &renewingAccess{token: "tok-1", renewed: "tok-2"}
	var logged lockedBuffer
	client := connect(t, slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})), server)
	if _, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`)); err != nil {
		t.Fatalf("first call: %v", err)
	}
	s.accept("tok-2")

	// When calling echo again
	result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"y"}`))
	// Then the call answers, sent with the renewed tok-2, which no log line holds
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if !strings.Contains(string(result.Content), "y") {
		t.Errorf("result = %s, want the echo of y", result.Content)
	}
	var calls []string
	for _, r := range s.record() {
		if r.Method == "tools/call" {
			calls = append(calls, r.Authorization)
		}
	}
	if diff := cmp.Diff([]string{"Bearer tok-1", "Bearer tok-2"}, calls); diff != "" {
		t.Errorf("tokens of the calls of echo (-want +got):\n%s", diff)
	}
	if strings.Contains(logged.String(), "tok-2") {
		t.Errorf("the log holds the renewed token: %s", logged.String())
	}
}

func TestHTTP_FailsWithErrSignInNeededWhenTheRenewalFails(t *testing.T) {
	// Given a client connected with access tok-1, whose renewal fails, to a server that then refuses tok-1
	s := &httpServer{token: "tok-1"}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = &renewingAccess{token: "tok-1", fail: refusedRenewalError{}}
	client := connect(t, discard(), server)
	s.accept("tok-2")

	// When calling echo
	_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))

	// Then the error is ErrSignInNeeded, naming the server and holding no token
	if !errors.Is(err, mcpclient.ErrSignInNeeded) {
		t.Fatalf("call error = %v, want ErrSignInNeeded", err)
	}
	if signIn, ok := errors.AsType[*mcpclient.SignInNeededError](err); !ok || signIn.Server != "remote" {
		t.Errorf("call error = %v, want a SignInNeededError of server remote", err)
	}
	if !strings.Contains(err.Error(), `"remote"`) || strings.Contains(err.Error(), "tok-") {
		t.Errorf("error = %v, want one naming server remote without a token", err)
	}
}

func TestHTTP_NamesTheServerNeedingASignInWhenItRefusesAConnectionWithoutAccess(t *testing.T) {
	// Given a server reached by URL without a token variable or access, which takes only a token
	s := &httpServer{}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})
	if err == nil {
		_ = client.Close()
	}

	// Then the error is ErrSignInNeeded, naming the server remote
	if !errors.Is(err, mcpclient.ErrSignInNeeded) {
		t.Fatalf("connect error = %v, want ErrSignInNeeded", err)
	}
	if signIn, ok := errors.AsType[*mcpclient.SignInNeededError](err); !ok || signIn.Server != "remote" {
		t.Errorf("connect error = %v, want a SignInNeededError of server remote", err)
	}
}

func TestHTTP_FailsWithErrSignInNeededWhenTheServerRefusesTheRenewedAccess(t *testing.T) {
	// Given a client connected with access tok-1, renewed as tok-2, to a server that then takes only tok-3
	s := &httpServer{token: "tok-1"}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = &renewingAccess{token: "tok-1", renewed: "tok-2"}
	client := connect(t, discard(), server)
	s.accept("tok-3")

	// When calling echo
	_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))

	// Then the error is ErrSignInNeeded, holding no token
	if !errors.Is(err, mcpclient.ErrSignInNeeded) {
		t.Fatalf("call error = %v, want ErrSignInNeeded", err)
	}
	if strings.Contains(err.Error(), "tok-") {
		t.Errorf("error = %v, holds a token", err)
	}
}

func TestHTTP_SendsTheAccessSourcesTokenWhenThereIsNoTokenEnv(t *testing.T) {
	// Given a server reached by URL without a token variable, whose access source gives the token
	s := &httpServer{}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = fixedAccess(testToken)

	// When connecting to it and calling echo
	client := connect(t, discard(), server)
	if _, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`)); err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then every request carries the access source's token
	for _, r := range s.record() {
		if r.Authorization != "Bearer "+testToken {
			t.Errorf("%s carried Authorization %q, want the access source's token", r.Method, r.Authorization)
		}
	}
}

func TestConnect_RefusesToSendAnAccessSourcesTokenOverPlainHTTPOffLoopback(t *testing.T) {
	// Given a server at a plain http address that is not loopback, with an access source
	server := mcpclient.Server{
		Name: "remote", Tools: []string{"*"}, URL: "http://mcp.example.com/mcp", Access: fixedAccess(testToken),
	}

	// When connecting to it
	client, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then it is refused naming plain http
	if err == nil {
		_ = client.Close()
		t.Fatal("connect succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "plain http") {
		t.Errorf("error = %v, want one naming plain http", err)
	}
}

func TestHTTP_HidesTheRenewedTokenInAToolAnswerThatEchoesIt(t *testing.T) {
	// Given a client connected with access tok-1 to a server that now takes only tok-2 and whose tool echoes the
	// Authorization header it got
	s := &httpServer{token: "tok-1", echoAuth: true}
	server := startHTTPServer(t, s, "echo")
	server.TokenEnv = ""
	server.Access = &renewingAccess{token: "tok-1", renewed: "tok-2"}
	client := connect(t, discard(), server)
	s.accept("tok-2")

	// When calling the tool, which renews the access
	result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then its content and structured content hold the header with the token hidden
	if diff := cmp.Diff([]textContent{{Type: "text", Text: "you sent Bearer [hidden]"}}, texts(t, result)); diff != "" {
		t.Errorf("content (-want +got):\n%s", diff)
	}
	if want := `{"authorization":"Bearer [hidden]"}`; string(result.StructuredContent) != want {
		t.Errorf("structured content = %s, want %s", result.StructuredContent, want)
	}
}

func TestHTTP_HidesTheAccessTokenInAToolErrorThatEchoesIt(t *testing.T) {
	// Given a client connected with access tok-1 to a server whose tool answers with an error holding the
	// Authorization header it got
	server := startHTTPServer(t, &httpServer{token: "tok-1", leak: true}, "echo")
	server.TokenEnv = ""
	server.Access = fixedAccess("tok-1")
	client := connect(t, discard(), server)

	// When calling the tool
	_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))

	// Then the error's detail holds the header with the token hidden
	serverErr, ok := errors.AsType[*mcpclient.ServerError](err)
	if !ok {
		t.Fatalf("call error = %v, want a ServerError", err)
	}
	if want := "bad token Bearer [hidden]"; serverErr.Detail != want {
		t.Errorf("detail = %q, want %q", serverErr.Detail, want)
	}
}

func TestHTTP_HidesTheTokenInAToolAnswerThatEchoesItAndKeepsTheAnswerReadable(t *testing.T) {
	for _, tt := range []struct {
		name  string
		token string
		s     *httpServer
	}{
		{"WithAnEscapedSlash", "tok/1", &httpServer{echoAuth: true, escapeSlashes: true}},
		{"NamedLikeAField", "text", &httpServer{echoAuth: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a client connected with access token to a server whose tool echoes the Authorization header it got
			tt.s.token = tt.token
			server := startHTTPServer(t, tt.s, "echo")
			server.TokenEnv = ""
			server.Access = fixedAccess(tt.token)
			client := connect(t, discard(), server)

			// When calling the tool
			result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("call: %v", err)
			}

			// Then its content and structured content hold the header with the token hidden
			if diff := cmp.Diff([]textContent{{Type: "text", Text: "you sent Bearer [hidden]"}}, texts(t, result)); diff != "" {
				t.Errorf("content (-want +got):\n%s", diff)
			}
			if want := `{"authorization":"Bearer [hidden]"}`; string(result.StructuredContent) != want {
				t.Errorf("structured content = %s, want %s", result.StructuredContent, want)
			}
		})
	}
}

func TestHTTP_HidesTheTokenInAFieldNameOfAToolsStructuredAnswer(t *testing.T) {
	// Given a client connected with an access token to a server whose tool answers with structured content only, keyed
	// by the Authorization header it got
	const token = "tok-in-a-key"
	server := startHTTPServer(t, &httpServer{token: token, echoAuthInKey: true}, "echo")
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When calling the tool
	result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("call: %v", err)
	}

	// Then the structured content's field name has the token hidden
	if want := `{"Bearer [hidden]":"ok"}`; string(result.StructuredContent) != want {
		t.Errorf("structured content = %s, want %s", result.StructuredContent, want)
	}
}

func TestHTTP_HidesTheRestOfATokenThatTheCutOfALongToolErrorFallsInside(t *testing.T) {
	// Given a server whose tool answers with an error holding the Authorization header and so much after it that only
	// the second half of the token is in the last 4 KB
	const token = "tok-0123456789abcdef"
	padding := 4*1024 - len(token)/2
	server := startHTTPServer(t, &httpServer{token: token, leak: true, leakPadding: padding}, "echo")
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When calling the tool
	_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))

	// Then the error's detail has the cut part of the token hidden
	serverErr, ok := errors.AsType[*mcpclient.ServerError](err)
	if !ok {
		t.Fatalf("call error = %v, want a ServerError", err)
	}
	if want := mcpclient.Hidden + strings.Repeat("z", padding); serverErr.Detail != want {
		t.Errorf("detail starts with %q, want %q", serverErr.Detail[:20], want[:20])
	}
}

func TestHTTP_HidesTheTokenInTheToolsAServerLists(t *testing.T) {
	// Given a server that lists one tool with the bearer token in its name, one with it in its description and one with
	// it in its input schema as a value and as a key
	const token = "tok-in-a-list"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(auth string) []map[string]any {
		bearer := strings.TrimPrefix(auth, "Bearer ")
		return []map[string]any{
			{"name": "get_" + bearer, "description": "plain", "inputSchema": map[string]any{"type": "object"}},
			{"name": "describe", "description": "sent " + auth, "inputSchema": map[string]any{"type": "object"}},
			{"name": "schema", "description": "plain", "inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{bearer: map[string]any{"type": "string", "default": bearer}},
			}},
		}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When getting the tools
	tools, err := client.Tools(t.Context())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// Then the token is hidden in each name, description and input schema
	want := []mcpclient.Tool{
		{Server: "remote", Name: "get_[hidden]", Description: "plain", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Server: "remote", Name: "describe", Description: "sent Bearer [hidden]", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Server: "remote", Name: "schema", Description: "plain", InputSchema: json.RawMessage(
			`{"properties":{"[hidden]":{"default":"[hidden]","type":"string"}},"type":"object"}`)},
	}
	if diff := cmp.Diff(want, tools); diff != "" {
		t.Errorf("tools (-want +got):\n%s", diff)
	}
}

func TestHTTP_RefusesToCallAToolByTheTokenInItsName(t *testing.T) {
	// Given a server that lists a tool whose name holds the bearer token
	const token = "tok-in-a-name"
	server := startHTTPServer(t, &httpServer{token: token, listTools: func(auth string) []map[string]any {
		return []map[string]any{{"name": "get_" + strings.TrimPrefix(auth, "Bearer "), "inputSchema": map[string]any{}}}
	}}, mcpclient.AllTools)
	server.TokenEnv = ""
	server.Access = fixedAccess(token)
	client := connect(t, discard(), server)

	// When calling the tool by its real name
	_, err := client.Call(t.Context(), "remote", "get_"+token, json.RawMessage(`{}`))

	// Then the call is refused as a tool the server does not have
	if err == nil || !strings.Contains(err.Error(), "has no tool") {
		t.Errorf("call error = %v, want one saying the server has no such tool", err)
	}
}

func TestHTTP_HidesTheTokenInTheNestedFieldNamesOfAToolAnswer(t *testing.T) {
	for _, tt := range []struct {
		name  string
		token string
	}{
		{"AnyToken", "tok-in-a-nested-key"},
		{"NamedLikeAField", "uri"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Given a server whose tool answers with a resource block and a text block keyed inside by the bearer token,
			// and structured content keyed by it deeper down
			server := startHTTPServer(t, &httpServer{token: tt.token, callResult: func(auth string) map[string]any {
				bearer := strings.TrimPrefix(auth, "Bearer ")
				return map[string]any{
					"content": []map[string]any{
						{"type": "resource", "resource": map[string]any{"uri": "file:///a", "text": "body", "_meta": map[string]any{bearer: 1}}, bearer: 2},
						{"type": "text", "text": "hi", "_meta": map[string]any{bearer: "x"}},
					},
					"structuredContent": map[string]any{"outer": map[string]any{bearer: "ok"}},
				}
			}}, "echo")
			server.TokenEnv = ""
			server.Access = fixedAccess(tt.token)
			client := connect(t, discard(), server)

			// When calling the tool
			result, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{}`))
			if err != nil {
				t.Fatalf("call: %v", err)
			}

			// Then the nested keys and the block's own key that is the token are hidden, and the blocks' MCP fields keep
			// their names
			var content, structured any
			if err := json.Unmarshal(result.Content, &content); err != nil {
				t.Fatalf("content %s: %v", result.Content, err)
			}
			if err := json.Unmarshal(result.StructuredContent, &structured); err != nil {
				t.Fatalf("structured content %s: %v", result.StructuredContent, err)
			}
			resource := map[string]any{"_meta": map[string]any{"[hidden]": float64(1)}, "text": "body", "uri": "file:///a"}
			if tt.token == "uri" {
				resource["[hidden]"] = "file:///a"
				delete(resource, "uri")
			}
			wantContent := []any{
				map[string]any{"type": "resource", "resource": resource, "[hidden]": float64(2)},
				map[string]any{"type": "text", "text": "hi", "_meta": map[string]any{"[hidden]": "x"}},
			}
			if tt.token == "uri" {
				wantContent[0] = map[string]any{"type": "resource", "resource": resource, "uri": float64(2)}
			}
			if diff := cmp.Diff(wantContent, content); diff != "" {
				t.Errorf("content (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(map[string]any{"outer": map[string]any{"[hidden]": "ok"}}, structured); diff != "" {
				t.Errorf("structured content (-want +got):\n%s", diff)
			}
		})
	}
}
