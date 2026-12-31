package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/httpapi"
)

// gateOutcome is what a call behind a gate got, and whether its handler ran.
type gateOutcome struct {
	Status   int
	NotTaken string
	Ran      bool
}

// callGate sends one call through h and answers what it got and whether handler ran, reported by ran.
func callGate(t *testing.T, h http.Handler, header string, ran *bool) gateOutcome {
	t.Helper()
	*ran = false
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs/7/stop", nil)
	if header != "" {
		req.Header.Set("X-Through", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return gateOutcome{rec.Code, rec.Header().Get(factory.NotTakenHeader), *ran}
}

func TestGate_AnswersEachNewCallAtOnceThatTheEngineIsStoppingAndDidNotTakeIt(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate that is closed
	ran := false
	gate := &httpapi.Gate{}
	h := gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	gate.Close(t.Context())

	// When a call comes
	got := callGate(t, h, "", &ran)

	// Then it is answered 503 with the not-taken header, and the handler never ran
	want := gateOutcome{Status: http.StatusServiceUnavailable, NotTaken: "stopping"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestGate_LetsInACallThroughLetsInAfterItIsClosed(t *testing.T) {
	t.Parallel()

	// Given a handler behind a closed gate that lets in calls with the header X-Through: local
	ran := false
	gate := &httpapi.Gate{Through: func(r *http.Request) bool { return r.Header.Get("X-Through") == "local" }}
	h := gate.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	gate.Close(t.Context())

	// When such a call comes
	got := callGate(t, h, "local", &ran)

	// Then its handler carries it out
	if diff := cmp.Diff(gateOutcome{Status: http.StatusOK, Ran: true}, got); diff != "" {
		t.Errorf("call (-want +got):\n%s", diff)
	}
}

func TestGate_CloseWaitsForACallItTookBeforeToEnd(t *testing.T) {
	t.Parallel()

	// Given a handler behind a gate that is carrying out a call until it is released
	entered, release := make(chan struct{}), make(chan struct{})
	var ended atomic.Bool
	gate := &httpapi.Gate{}
	h := gate.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
		ended.Store(true)
	}))
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	answered := make(chan string, 1)
	go func() { answered <- post(t, server.URL) }()
	<-entered

	// When the gate is closed, and the call is released once Close has started
	closing := make(chan struct{})
	endedAtClose := make(chan bool, 1)
	go func() {
		close(closing)
		gate.Close(context.Background())
		endedAtClose <- ended.Load()
	}()
	<-closing
	close(release)

	// Then Close returned only after the call had ended, and the call was carried out
	if !<-endedAtClose {
		t.Error("Close returned while the call it took was under way")
	}
	if got := <-answered; got != "done" {
		t.Errorf("call answered %q, want done", got)
	}
}

// post posts an empty body to url and answers the body of the answer, or the error.
func post(t *testing.T, url string) string {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
