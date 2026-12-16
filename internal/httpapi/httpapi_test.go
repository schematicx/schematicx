package httpapi_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/store"
)

const accessToken = "the-access-token"

var start = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advanceDays(days int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Duration(days) * 24 * time.Hour)
}

type fixture struct {
	server *httptest.Server
	store  *store.Store
	clock  *clock
}

// newServer serves the real router on a migrated database whose access token is accessToken, with 90 idle days.
func newServer(t *testing.T) fixture {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	sum := sha256.Sum256([]byte(accessToken))
	if err := s.SetAccessTokenHash(t.Context(), hex.EncodeToString(sum[:]), start); err != nil {
		t.Fatalf("set access token: %v", err)
	}
	c := &clock{t: start}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(httpapi.New(logger, s, 90, c.now))
	t.Cleanup(server.Close)
	return fixture{server: server, store: s, clock: c}
}

type signInResult struct {
	StatusCode int
	Header     http.Header
	cookies    []*http.Cookie
}

func (r signInResult) Cookies() []*http.Cookie { return r.cookies }

func signIn(t *testing.T, server *httptest.Server, body string) signInResult {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/session",
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("POST /api/session: %v", err)
	}
	_ = resp.Body.Close()
	return signInResult{StatusCode: resp.StatusCode, Header: resp.Header, cookies: resp.Cookies()}
}

func sessionCookie(t *testing.T, server *httptest.Server) *http.Cookie {
	t.Helper()
	resp := signIn(t, server, `{"token":"`+accessToken+`"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("sign in = %d, want 204", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == httpapi.SessionCookie {
			return c
		}
	}
	t.Fatalf("sign in set no %s cookie", httpapi.SessionCookie)
	return nil
}

func getWithCookie(t *testing.T, server *httptest.Server, path string, cookie *http.Cookie) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func get(t *testing.T, f fixture, path string) (int, string) {
	t.Helper()
	server := f.server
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

func TestSignIn_RightTokenSetsAStrictHTTPOnlyCookieThatOpensTheSession(t *testing.T) {
	// Given the router with an access token
	f := newServer(t)

	// When posting the right token
	resp := signIn(t, f.server, `{"token":"`+accessToken+`"}`)

	// Then it answers 204 with an HttpOnly, SameSite=Strict, Path=/ cookie that opens GET /api/session
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/session = %d, want 204", resp.StatusCode)
	}
	setCookie := resp.Header.Get("Set-Cookie")
	for _, attr := range []string{"HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(setCookie, attr) {
			t.Errorf("Set-Cookie %q lacks %s", setCookie, attr)
		}
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == httpapi.SessionCookie {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("no %s cookie in %q", httpapi.SessionCookie, setCookie)
	}
	if code := getWithCookie(t, f.server, "/api/session", cookie); code != http.StatusNoContent {
		t.Errorf("GET /api/session with the cookie = %d, want 204", code)
	}
}

func TestSignIn_RefusesWithoutACookie(t *testing.T) {
	for name, body := range map[string]string{
		"wrong token":    `{"token":"not-the-token"}`,
		"malformed body": `{"token":`,
		"empty body":     ``,
	} {
		t.Run(name, func(t *testing.T) {
			// Given the router with an access token
			f := newServer(t)

			// When posting the body
			resp := signIn(t, f.server, body)

			// Then it answers 401 and sets no cookie
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("POST /api/session = %d, want 401", resp.StatusCode)
			}
			if got := resp.Header.Values("Set-Cookie"); len(got) != 0 {
				t.Errorf("Set-Cookie = %q, want none", got)
			}
		})
	}
}

func TestSignIn_StoresTheSessionIDOnlyAsItsSHA256(t *testing.T) {
	// Given the router with an access token
	f := newServer(t)

	// When signing in
	cookie := sessionCookie(t, f.server)

	// Then the store knows the session by the SHA-256 of the cookie's value, not by the value
	sum := sha256.Sum256([]byte(cookie.Value))
	if _, err := f.store.SessionLastUsedAt(t.Context(), hex.EncodeToString(sum[:])); err != nil {
		t.Errorf("session by SHA-256 of the cookie: %v", err)
	}
	if _, err := f.store.SessionLastUsedAt(t.Context(), cookie.Value); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("session by the raw cookie value: err = %v, want sql.ErrNoRows", err)
	}
}

func TestSession_ExpiresAfterTheIdleDays(t *testing.T) {
	for _, tc := range []struct {
		days int
		want int
	}{
		{days: 89, want: http.StatusNoContent},
		{days: 90, want: http.StatusUnauthorized},
	} {
		t.Run(strconv.Itoa(tc.days), func(t *testing.T) {
			// Given a session, with 90 idle days allowed, left unused for the days
			f := newServer(t)
			cookie := sessionCookie(t, f.server)
			f.clock.advanceDays(tc.days)

			// When getting /api/session with its cookie
			code := getWithCookie(t, f.server, "/api/session", cookie)

			// Then the answer is the expected one
			if code != tc.want {
				t.Errorf("GET /api/session after %d idle days = %d, want %d", tc.days, code, tc.want)
			}
		})
	}
}

func TestSession_UseRenewsIt(t *testing.T) {
	// Given a session used at day 60, with 90 idle days allowed
	f := newServer(t)
	cookie := sessionCookie(t, f.server)
	f.clock.advanceDays(60)
	if code := getWithCookie(t, f.server, "/api/session", cookie); code != http.StatusNoContent {
		t.Fatalf("GET /api/session at day 60 = %d, want 204", code)
	}

	// When getting /api/session at day 120
	f.clock.advanceDays(60)
	code := getWithCookie(t, f.server, "/api/session", cookie)

	// Then it still answers 204
	if code != http.StatusNoContent {
		t.Errorf("GET /api/session at day 120 = %d, want 204", code)
	}
}

func TestRouter_AnswersAPIPathsWith401WithoutASession(t *testing.T) {
	for _, cookie := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{name: "no cookie"},
		{name: "unknown cookie", cookie: &http.Cookie{Name: httpapi.SessionCookie, Value: "unknown"}},
	} {
		for _, path := range []string{"/api/session", "/api/work-items", "/api/"} {
			t.Run(cookie.name+" "+path, func(t *testing.T) {
				// Given the router, with a session signed in by someone else
				f := newServer(t)
				sessionCookie(t, f.server)

				// When getting the API path with the cookie
				code := getWithCookie(t, f.server, path, cookie.cookie)

				// Then it answers 401
				if code != http.StatusUnauthorized {
					t.Errorf("GET %s = %d, want 401", path, code)
				}
			})
		}
	}
}
