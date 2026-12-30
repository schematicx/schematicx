package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gatewayjobs"
)

func TestEngineServer_HoldsTheGatewaysWantedForItsFullTimeAfterTheSignal(t *testing.T) {
	// Given the engine's server with a job the gateway took, whose caller still waits, and the signal given
	const holdFor = 500 * time.Millisecond
	board := gatewayjobs.NewBoard()
	handler := gatewayjobs.NewHandler(board, "jobs-key", slog.New(slog.DiscardHandler))
	handler.HoldFor = holdFor
	ctx, signal := context.WithCancel(t.Context())
	server := httptest.NewUnstartedServer(nil)
	server.Config = engineServer(ctx, handler, http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	server.Start()
	t.Cleanup(func() {
		board.Close()
		server.Close()
	})
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			"http://gateway.invalid/gateway/v1/repos/acme/widgets/git/push", strings.NewReader(`{}`))
		if err != nil {
			return
		}
		if resp, err := (&http.Client{Transport: board}).Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	taker := &gatewayjobs.Taker{BaseURL: server.URL, Key: "jobs-key", HTTP: server.Client(), RetryWait: time.Millisecond}
	j, _, err := taker.Take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	signal()

	// When the gateway asks whether the job is still wanted
	asked := time.Now()
	wanted, err := taker.Wanted(t.Context(), j.ID)

	// Then the request is held for its full time, not answered at once, and the job is still wanted
	if held := time.Since(asked); held < holdFor || !wanted || err != nil {
		t.Errorf("Wanted = %v, %v after %v; want true, nil after at least %v", wanted, err, held, holdFor)
	}
}
