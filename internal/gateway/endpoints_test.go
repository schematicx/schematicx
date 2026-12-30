package gateway_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
)

// pathValues fill each wildcard of an endpoint's pattern with a value the endpoint takes: repo is run 1's repo.
var pathValues = map[string]string{
	"owner": "acme", "number": "1", "sha": "abc123", "thread": "T1", "run": "1", "label": "bug",
}

var wildcard = regexp.MustCompile(`\{(\w+)\}`)

// requestTo is a request to e with its wildcards filled.
func requestTo(t *testing.T, e gateway.Endpoint) *http.Request {
	t.Helper()
	path := wildcard.ReplaceAllStringFunc(e.Path, func(w string) string {
		name := strings.Trim(w, "{}")
		if name == "repo" && strings.HasPrefix(e.Path, gateway.GitPrefix) {
			return "widget.git"
		}
		if name == "repo" {
			return "widget"
		}
		value, ok := pathValues[name]
		if !ok {
			t.Fatalf("no value for {%s} in %s", name, e.Path)
		}
		return value
	})
	target := "http://localhost" + path
	if e.Service != "" {
		target += "?service=" + e.Service
	}
	return httptest.NewRequestWithContext(t.Context(), e.Method, target, strings.NewReader("{}"))
}

func lets(e gateway.Endpoint, kind string) bool {
	return map[string]bool{"engine": e.Engine, "run": e.Run, "git": e.Git, "runner": e.Runner}[kind]
}

// wrongKeyFor is a wrong key of a kind of caller e lets in.
func wrongKeyFor(e gateway.Endpoint) string {
	if e.Engine {
		return "Bearer not-the-key"
	}
	return basic("1", "not-the-key")
}

func TestServer_RefusesEveryEndpointWithoutAKeyOfACallerItLetsIn(t *testing.T) {
	t.Parallel()

	// Given a gateway whose stand-in GitHub, git's included, counts its requests, with run 1 granted acme/widget, and
	// the keys of the engine, of run 1's API, of run 1's git and of the runner
	var calls atomic.Int64
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(standIn.Close)
	copies := t.TempDir()
	s, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("key")}, nil,
		gateway.CopiesConfig{Dir: copies, URL: func(r string) string { return standIn.URL + "/" + r + ".git" }},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	grantRun(t, s.Copies(), 1)
	keys := map[string]http.Header{
		"engine": {"Authorization": {gateway.EngineAuthorization(s)}},
		"run":    {"Authorization": {gateway.EngineAuthorization(s)}, gateway.RunHeader: {"1"}},
		"git":    {"Authorization": {s.Copies().RunAuthorization(1)}},
		"runner": {"Authorization": {s.Copies().RunnerAuthorization()}},
	}

	for _, e := range gateway.Endpoints() {
		refused := map[string]http.Header{"no key": {}, "a wrong key": {"Authorization": {wrongKeyFor(e)}}}
		for _, kind := range []string{"engine", "run", "git", "runner"} {
			if !lets(e, kind) {
				refused["the key of the "+kind] = keys[kind]
			}
		}
		for name, header := range refused {
			// When the endpoint is called with it
			req := requestTo(t, e)
			for k, v := range header {
				req.Header[k] = v
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)

			// Then it is refused, and nothing reached GitHub or made a copy
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Errorf("%s %s?service=%s with %s: status = %d, want 401 or 403", e.Method, e.Path, e.Service, name,
					rec.Code)
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("the stand-in GitHub got %d requests, want none", n)
	}
	if _, err := os.Stat(filepath.Join(copies, "acme")); err == nil {
		t.Error("the copies' home has an acme folder, want none")
	}
}

func TestNew_StopsWhenAnEndpointDoesNotSayWhoMayUseIt(t *testing.T) {
	t.Parallel()

	// Given a list of endpoints, one of which says no one may use it
	list := []gateway.Endpoint{
		{Method: "GET", Path: "/gateway/v1/login", Engine: true},
		{Method: "POST", Path: "/gateway/v1/repos/{owner}/{repo}/issues"},
	}

	// When the gateway is made from it
	_, err := gateway.NewServerListing(list)

	// Then it stops with an error naming that endpoint
	if err == nil || !strings.Contains(err.Error(), "POST /gateway/v1/repos/{owner}/{repo}/issues") {
		t.Errorf("err = %v, want it to name POST /gateway/v1/repos/{owner}/{repo}/issues", err)
	}
}
