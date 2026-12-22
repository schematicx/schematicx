package github_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/github"
)

func TestWithExchangeTimeout_GivesEachExchangeOfOneReadItsOwnTimeout(t *testing.T) {
	// Given a fake GitHub that takes 600ms to answer each of abc's check runs and commit statuses
	mux := http.NewServeMux()
	slow := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(600 * time.Millisecond)
			_, _ = w.Write([]byte(body))
		}
	}
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", slow(`{"check_runs":[]}`))
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", slow(`{"statuses":[]}`))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading the checks of abc with each exchange limited to 1s
	_, err := client.Checks(github.WithExchangeTimeout(t.Context(), time.Second), "acme/widgets", "abc")

	// Then the read succeeds, though both exchanges together took longer than 1s
	if err != nil {
		t.Errorf("Checks = %v, want both exchanges answered", err)
	}
}

func TestWithExchangeTimeout_EndsAnExchangeThatTakesLongerThanItsTimeout(t *testing.T) {
	// Given a fake GitHub that never answers the read of pull request #5
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/5", func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t1")}

	// When reading pull request #5 with each exchange limited to 50ms
	_, err := client.PullRequest(github.WithExchangeTimeout(t.Context(), 50*time.Millisecond), "acme/widgets", 5)

	// Then the read fails with the exchange's deadline
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("PullRequest = %v, want context.DeadlineExceeded", err)
	}
}
