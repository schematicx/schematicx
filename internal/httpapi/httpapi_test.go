package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/httpapi"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC) }
	server := httptest.NewServer(httpapi.New(logger, now))
	t.Cleanup(server.Close)
	return server
}

func get(t *testing.T, server *httptest.Server, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", path, err)
	}
	return resp.StatusCode, string(body)
}

func TestRouter_ServesTheClientIndexAtTheRoot(t *testing.T) {
	// Given the router
	server := newServer(t)

	// When getting /
	code, body := get(t, server, "/")

	// Then it answers 200 with the client's index.html
	if code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", code)
	}
	if !strings.Contains(body, "<title>Schematicx</title>") {
		t.Errorf("GET / body %q is not the client's index.html", body)
	}
}

var assetRef = regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)

func TestRouter_ServesAnAssetTheIndexReferences(t *testing.T) {
	// Given the router and an asset path named in the index
	server := newServer(t)
	_, index := get(t, server, "/")
	match := assetRef.FindStringSubmatch(index)
	if match == nil {
		t.Fatalf("index %q references no asset", index)
	}

	// When getting that asset
	code, _ := get(t, server, match[1])

	// Then it answers 200
	if code != http.StatusOK {
		t.Errorf("GET %s = %d, want 200", match[1], code)
	}
}

func TestRouter_AnswersEveryAPIPathWith401(t *testing.T) {
	for _, path := range []string{"/api/session", "/api/work-items", "/api/"} {
		t.Run(path, func(t *testing.T) {
			// Given the router, with no session
			server := newServer(t)

			// When getting the API path
			code, _ := get(t, server, path)

			// Then it answers 401
			if code != http.StatusUnauthorized {
				t.Errorf("GET %s = %d, want 401", path, code)
			}
		})
	}
}
