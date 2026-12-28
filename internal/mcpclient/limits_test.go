package mcpclient_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/mcpclient"
)

// longLimit is a call limit far above how long the client takes to give up on a server that breaks a size limit.
const longLimit = 30 * time.Second

func TestCall_AProgramThatWritesAMessageLargerThanTheLimitIsEndedAndTheCallSaysItStopped(t *testing.T) {
	// Given a program that answers a call with more bytes than a message may have, and never a newline
	flood, _ := modeServer(t, "flood", modeFlood, "echo")
	flood.CallTimeout = longLimit
	client := connect(t, discard(), flood)

	// When calling echo on it
	_, err := echo(t, client, "flood", "x")

	// Then the call fails saying the server stopped
	if !errors.Is(err, mcpclient.ErrServerStopped) {
		t.Errorf("error = %v, want one that is ErrServerStopped", err)
	}
}

func TestCall_AProgramThatSendsMoreRequestsThanItReadsAnswersToIsEndedAndTheCallSaysItStopped(t *testing.T) {
	// Given a program that stops reading its input at a call and sends thousands of pings
	flood, _ := modeServer(t, "flood", modePingFlood, "echo")
	flood.CallTimeout = longLimit
	client := connect(t, discard(), flood)

	// When calling echo on it
	_, err := echo(t, client, "flood", "x")

	// Then the call fails saying the server stopped
	if !errors.Is(err, mcpclient.ErrServerStopped) {
		t.Errorf("error = %v, want one that is ErrServerStopped", err)
	}
}

func TestCall_AProgramThatSendsMoreRequestsThanItReadsAnswersToIsEndedWithOneWarning(t *testing.T) {
	// Given a program that stops reading its input at a call and sends thousands of pings, with the log in a buffer
	var logged lockedBuffer
	flood, _ := modeServer(t, "flood", modePingFlood, "echo")
	flood.CallTimeout = longLimit
	client := connect(t, slog.New(slog.NewTextHandler(&logged, nil)), flood)

	// When calling echo on it and closing the client
	_, _ = echo(t, client, "flood", "x")
	if err := client.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Then the log says once that it was ended for too many requests
	if got := strings.Count(logged.String(), "too many requests"); got != 1 {
		t.Errorf("warnings about too many requests = %d, want 1; log:\n%s", got, logged.String())
	}
}

func TestHTTP_AnEventLargerThanTheLimitFailsTheCallBeforeItsTimeLimit(t *testing.T) {
	// Given a server reached by URL that answers a call with an event of many short data lines, larger than a message
	// may be, and keeps the stream open
	server := startHTTPServer(t, &httpServer{flood: true}, "echo")
	server.CallTimeout = longLimit
	client := connect(t, discard(), server)

	// When calling echo on it
	_, err := echo(t, client, "remote", "x")

	// Then the call fails saying the event is too large
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("error = %v, want one saying the event is larger than the limit", err)
	}
}

func TestHTTP_CloseWhileAnEventIsUnfinishedFailsTheCallSayingTheClientClosed(t *testing.T) {
	// Given a call whose event stream holds the first line of an event that never ends
	s := &httpServer{cut: make(chan struct{}, 1)}
	client := connect(t, discard(), startHTTPServer(t, s, "echo"))
	calls := make(chan error, 1)
	go func() {
		_, err := client.Call(t.Context(), "remote", "echo", json.RawMessage(`{"text":"x"}`))
		calls <- err
	}()
	select {
	case <-s.cut:
	case <-time.After(10 * time.Second):
		t.Fatal("the client did not answer the ping sent before the unfinished event")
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

func TestConnect_DoesNotFollowARedirectToAnotherAddress(t *testing.T) {
	// Given a server reached by URL that redirects every request, keeping its method and body, to another server
	var reached atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(other.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	t.Setenv(testTokenEnv, testToken)
	server := mcpclient.Server{Name: "remote", Tools: []string{"echo"}, URL: redirecting.URL + "/mcp", TokenEnv: testTokenEnv}

	// When connecting to it
	_, err := mcpclient.Connect(t.Context(), discard(), []mcpclient.Server{server})

	// Then connecting fails with the redirect's status, and the other server got nothing
	if err == nil || !strings.Contains(err.Error(), "status 307") {
		t.Errorf("connect error = %v, want one with status 307", err)
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the other server got %d requests, want 0", n)
	}
}
