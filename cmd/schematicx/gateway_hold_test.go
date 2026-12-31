package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/runner"
)

func TestRelayThroughTheGateway_HoldsAnMCPCallWhileTheEngineIsStoppedAndCarriesItOutOnceItIsBack(t *testing.T) {
	// Given a runner's relay reaching a stopped engine's address through the gateway's pass-through, which tells when it
	// first failed to reach it
	var lc net.ListenConfig
	reserved, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	engineAddr := reserved.Addr().String()
	_ = reserved.Close()
	refused := make(chan struct{})
	var once atomic.Bool
	through := gateway.PassThrough(&url.URL{Scheme: "http", Host: engineAddr}, []string{agentsMCPPrefix},
		&http.Transport{}, slog.New(slog.DiscardHandler))
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		through.ServeHTTP(rec, r)
		if rec.Code >= http.StatusInternalServerError && once.CompareAndSwap(false, true) {
			close(refused)
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(gw.Close)
	relay := &runner.Relay{Engine: gw.URL}
	if err := relay.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(relay.Stop)
	local, unregister, err := relay.Register(t.Context(), "http://engine.invalid/mcp/run-token", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unregister)

	// When an agent's MCP call comes while the engine is stopped, and the engine starts on its address after the
	// gateway failed to reach it
	var carried atomic.Int32
	answered := make(chan string, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, local, strings.NewReader(`{"id":1}`))
		if err != nil {
			answered <- err.Error()
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			answered <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		answered <- string(body)
	}()
	<-refused
	listener, err := lc.Listen(t.Context(), "tcp", engineAddr)
	if err != nil {
		t.Fatal(err)
	}
	engine := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			carried.Add(1)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
		})}
	go func() { _ = engine.Serve(listener) }()
	t.Cleanup(func() { _ = engine.Close() })

	// Then the call was carried out once and answered with the engine's result, not the maybe-carried-out error
	if got := <-answered; got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Errorf("the call answered %q, want the engine's result", got)
	}
	if n := carried.Load(); n != 1 {
		t.Errorf("the engine carried the call out %d times, want once", n)
	}
}
