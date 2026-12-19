package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/access"
	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/httpapi"
	agentrun "github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
)

func TestTokenReset_StoresTheHashOfTheNewlyPrintedToken(t *testing.T) {
	// Given a home that init has set up
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	hashBefore := storedTokenHash(t, home)

	// When resetting the token
	code, stdout, stderr := runCommand("token", "reset", "--home", home)

	// Then it prints a token once, whose hash replaced the one init stored
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, stderr)
	}
	token := tokenLine.FindString(stdout)
	if token == "" {
		t.Fatalf("stdout %q holds no token line", stdout)
	}
	if !strings.Contains(stdout, "access token:\n"+token+"\n") || !strings.Contains(stdout, "isn't shown again") {
		t.Errorf("stdout %q does not print the token the way init does", stdout)
	}
	got := storedTokenHash(t, home)
	if got != access.Hash(token) {
		t.Errorf("stored hash %s, want the new token's %s", got, access.Hash(token))
	}
	if got == hashBefore {
		t.Errorf("stored hash unchanged from init's")
	}
}

func TestTokenReset_PrintsALocalhostSignInLinkWhenTheConfigListensOnAWildcard(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:8080", ":8080"} {
		t.Run(listen, func(t *testing.T) {
			// Given an init home whose config listens on a wildcard host
			home := t.TempDir()
			mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
			rewriteConfig(t, home, func(c *config.Config) { c.Listen = listen })

			// When resetting the token
			code, stdout, stderr := runCommand("token", "reset", "--home", home)

			// Then stdout holds the sign-in link on localhost with the new token
			if code != 0 {
				t.Fatalf("token reset = %d, stderr %q; want 0", code, stderr)
			}
			token := tokenLine.FindString(stdout)
			want := "\nhttp://localhost:8080/#t=" + url.QueryEscape(token) + "\n"
			if token == "" || !strings.Contains(stdout, want) {
				t.Errorf("stdout %q does not hold the line %q", stdout, strings.TrimSpace(want))
			}
		})
	}
}

func TestTokenReset_PrintsTheSignInLinkOnTheAddressTheHostNameResolvesTo(t *testing.T) {
	// Given an init home whose config listens on a host name, which the server's host check knows only as its address
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	rewriteConfig(t, home, func(c *config.Config) { c.Listen = "localhost:8080" })

	// When resetting the token
	code, stdout, stderr := runCommand("token", "reset", "--home", home)

	// Then the sign-in link is on the resolved loopback address, as the server listens
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, stderr)
	}
	token := tokenLine.FindString(stdout)
	want := "\nhttp://127.0.0.1:8080/#t=" + url.QueryEscape(token) + "\n"
	if token == "" || !strings.Contains(stdout, want) {
		t.Errorf("stdout %q does not hold the line %q", stdout, strings.TrimSpace(want))
	}
}

func postSignIn(t *testing.T, base, token string) (int, []*http.Cookie) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	body := strings.NewReader(`{"token":"` + token + `"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/session", body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/session: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Cookies()
}

func sessionStatus(t *testing.T, base string, cookie *http.Cookie) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/session: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// serveRouter serves the real router on the home's database through httptest and returns its base URL.
func serveRouter(t *testing.T, home string) string {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	server := httptest.NewUnstartedServer(nil)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := &agentrun.Runner{Store: s}
	server.Config.Handler = httpapi.New(logger, s, &agentrun.Events{}, server.Listener.Addr().String(), 90, time.Now,
		workItemsSettings(config.Config{}, definition.Fixed(definition.Definition{})), runner, runner, runner)
	server.Start()
	t.Cleanup(server.Close)
	return server.URL
}

func TestTokenReset_SignsOutARunningServersSessionsAndOnlyTheNewTokenSignsIn(t *testing.T) {
	// Given the real router serving an init home through httptest, and a browser signed in to it with init's token
	home := t.TempDir()
	oldToken := tokenLine.FindString(mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"))
	base := serveRouter(t, home)
	status, cookies := postSignIn(t, base, oldToken)
	if status != http.StatusNoContent || len(cookies) == 0 {
		t.Fatalf("sign in with init's token = %d with cookies %v, want 204 and a cookie", status, cookies)
	}
	cookie := cookies[0]

	// When running token reset on that home while the server runs
	code, stdout, stderr := runCommand("token", "reset", "--home", home)
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, stderr)
	}
	newToken := tokenLine.FindString(stdout)

	// Then the old cookie and the old token answer 401, and the printed token signs in with 204
	if got := sessionStatus(t, base, cookie); got != http.StatusUnauthorized {
		t.Errorf("GET /api/session with the old cookie = %d, want 401", got)
	}
	if got, _ := postSignIn(t, base, oldToken); got != http.StatusUnauthorized {
		t.Errorf("sign in with the old token = %d, want 401", got)
	}
	if got, _ := postSignIn(t, base, newToken); got != http.StatusNoContent {
		t.Errorf("sign in with the new token = %d, want 204", got)
	}
}

func TestTokenReset_WritesTheTokenNowhereButStdout(t *testing.T) {
	// Given a home that init has set up, and a logger at debug level
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	var out, errOut, logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// When resetting the token
	code := run([]string{"token", "reset", "--home", home}, strings.NewReader(""), &out, &errOut, logger)

	// Then neither stderr nor the log holds the printed token
	if code != 0 {
		t.Fatalf("token reset = %d, stderr %q; want 0", code, errOut.String())
	}
	token := tokenLine.FindString(out.String())
	if token == "" {
		t.Fatalf("stdout %q holds no token line", out.String())
	}
	if strings.Contains(errOut.String(), token) || strings.Contains(logs.String(), token) {
		t.Errorf("the token reached stderr %q or the log %q", errOut.String(), logs.String())
	}
}

func TestTokenReset_RefusesAHomeWithoutConfigAndCreatesNoDatabase(t *testing.T) {
	// Given a home folder with no config.yaml
	home := t.TempDir()

	// When resetting the token
	code, stdout, stderr := runCommand("token", "reset", "--home", home)

	// Then it exits 1 naming schematicx init, prints no token and leaves no database
	if code != 1 {
		t.Errorf("token reset = %d, want 1", code)
	}
	if !strings.Contains(stderr, "schematicx init") {
		t.Errorf("stderr %q does not name schematicx init", stderr)
	}
	if tokenLine.MatchString(stdout) {
		t.Errorf("stdout %q holds a token", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "schematicx.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("database: err = %v, want it absent", err)
	}
}

func TestToken_WithoutAKnownSubcommandPrintsTheUsage(t *testing.T) {
	for _, args := range [][]string{{"token"}, {"token", "renew"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			// Given no home at all

			// When running token with no or an unknown subcommand
			code, _, stderr := runCommand(args...)

			// Then it exits 2 with the usage
			if code != 2 {
				t.Errorf("code = %d, want 2", code)
			}
			if !strings.Contains(stderr, "token reset [--home <dir>]") {
				t.Errorf("stderr %q is not the usage", stderr)
			}
		})
	}
}
