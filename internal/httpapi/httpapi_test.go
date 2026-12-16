package httpapi_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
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
	handler http.Handler
	listen  string
	server  *httptest.Server
	store   *store.Store
	clock   *clock
}

// newRouter builds the real router for listen on a migrated database whose access token is accessToken, with 90 idle
// days.
func newRouter(t *testing.T, listen string) fixture {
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
	return fixture{handler: httpapi.New(logger, s, listen, 90, c.now), listen: listen, store: s, clock: c}
}

// newServer serves the real router, built for the server's own address, through newRouter.
func newServer(t *testing.T) fixture {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	f := newRouter(t, server.Listener.Addr().String())
	server.Config.Handler = f.handler
	server.Start()
	t.Cleanup(server.Close)
	f.server = server
	return f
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

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// signInFrom posts token to POST /api/session on the router as if from the IP address ip.
func signInFrom(t *testing.T, f fixture, ip, token string) *http.Response {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/session",
		strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":51234"
	req.Host = f.listen
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec.Result()
}

func failFiveTimes(t *testing.T, f fixture, ip string) {
	t.Helper()
	for i := range 5 {
		resp := signInFrom(t, f, ip, "wrong-token")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong token %d = %d, want 401", i+1, resp.StatusCode)
		}
	}
}

func TestSignIn_SixthWrongTokenFromOneAddressAnswers429WithTheMinutesLeft(t *testing.T) {
	// Given five wrong tokens from one address, each answered 401
	f := newServer(t)
	failFiveTimes(t, f, "192.0.2.7")

	// When a sixth wrong token comes from that address
	resp := signInFrom(t, f, "192.0.2.7", "wrong-token")
	defer func() { _ = resp.Body.Close() }()

	// Then it answers 429 with a JSON body whose retryAfterMinutes is a whole number from 1 to 15
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("sixth wrong token = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var body map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	minutes, err := strconv.Atoi(string(body["retryAfterMinutes"]))
	if err != nil || minutes < 1 || minutes > 15 {
		t.Errorf("retryAfterMinutes = %s, want a whole number from 1 to 15", body["retryAfterMinutes"])
	}
}

func TestSignIn_RightTokenFromALockedAddressAnswers429WithoutACookie(t *testing.T) {
	// Given an address locked by five wrong tokens
	f := newServer(t)
	failFiveTimes(t, f, "192.0.2.7")

	// When the right token comes from that address
	resp := signInFrom(t, f, "192.0.2.7", accessToken)
	_ = resp.Body.Close()

	// Then it answers 429 and sets no cookie
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("right token while locked = %d, want 429", resp.StatusCode)
	}
	if got := resp.Header.Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("Set-Cookie = %q, want none", got)
	}
}

func TestSignIn_RightTokenAnswers204OnceTheLockWindowHasPassed(t *testing.T) {
	// Given an address locked by five wrong tokens, and 15 minutes passed since
	f := newServer(t)
	failFiveTimes(t, f, "192.0.2.7")
	f.clock.advance(15 * time.Minute)

	// When the right token comes from that address
	resp := signInFrom(t, f, "192.0.2.7", accessToken)
	_ = resp.Body.Close()

	// Then it answers 204
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("right token after the window = %d, want 204", resp.StatusCode)
	}
}

func TestSignIn_LockOnOneAddressLeavesAnotherAddressOpen(t *testing.T) {
	// Given an address locked by five wrong tokens
	f := newServer(t)
	failFiveTimes(t, f, "192.0.2.7")

	// When a wrong token and then the right token come from a different address
	wrong := signInFrom(t, f, "198.51.100.3", "wrong-token")
	_ = wrong.Body.Close()
	right := signInFrom(t, f, "198.51.100.3", accessToken)
	_ = right.Body.Close()

	// Then the wrong token answers 401 and the right one 204
	if wrong.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token from another address = %d, want 401", wrong.StatusCode)
	}
	if right.StatusCode != http.StatusNoContent {
		t.Errorf("right token from another address = %d, want 204", right.StatusCode)
	}
}

func TestRouter_RefusesAForeignHostOrAMismatchedOriginWith403(t *testing.T) {
	const right = `{"token":"` + accessToken + `"}`
	for _, tc := range []struct {
		name   string
		method string
		path   string
		host   string
		origin string
		want   int
	}{
		{"listen host", http.MethodGet, "/", "127.0.0.1:4600", "", http.StatusOK},
		{"localhost with the listen port", http.MethodGet, "/", "localhost:4600", "", http.StatusOK},
		{"foreign host on the client", http.MethodGet, "/", "evil.example:4600", "", http.StatusForbidden},
		{"localhost on another port on the client", http.MethodGet, "/", "localhost:9999", "", http.StatusForbidden},
		{"host without a port on the client", http.MethodGet, "/", "127.0.0.1", "", http.StatusForbidden},
		{"foreign host on the API", http.MethodGet, "/api/session", "evil.example:4600", "", http.StatusForbidden},
		{"localhost on another port on the API", http.MethodGet, "/api/session", "localhost:9999", "", http.StatusForbidden},
		{"host without a port on the API", http.MethodGet, "/api/session", "127.0.0.1", "", http.StatusForbidden},
		{
			"sign-in from a foreign origin", http.MethodPost, "/api/session", "127.0.0.1:4600", "http://evil.example",
			http.StatusForbidden,
		},
		{
			"sign-in from the listen origin", http.MethodPost, "/api/session", "127.0.0.1:4600", "http://127.0.0.1:4600",
			http.StatusNoContent,
		},
		{"sign-in without an origin", http.MethodPost, "/api/session", "127.0.0.1:4600", "", http.StatusNoContent},
		{"get with a foreign origin", http.MethodGet, "/", "127.0.0.1:4600", "http://evil.example", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the router listening on 127.0.0.1:4600
			f := newRouter(t, "127.0.0.1:4600")

			// When a request arrives with the case's Host and Origin, carrying the right token when it posts
			var body io.Reader
			if tc.method == http.MethodPost {
				body = strings.NewReader(right)
			}
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, body)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			resp := rec.Result()
			_ = resp.Body.Close()

			// Then it answers the case's status, and a refusal sets no cookie
			if resp.StatusCode != tc.want {
				t.Errorf("%s %s with Host %q and Origin %q = %d, want %d",
					tc.method, tc.path, tc.host, tc.origin, resp.StatusCode, tc.want)
			}
			if tc.want == http.StatusForbidden && len(resp.Cookies()) > 0 {
				t.Errorf("refused request set cookies %v", resp.Cookies())
			}
		})
	}
}

func TestSession_TokenResetSignsOutTheOldCookieAndOnlyTheNewTokenSignsIn(t *testing.T) {
	// Given a browser signed in with the access token
	f := newServer(t)
	cookie := sessionCookie(t, f.server)

	// When the token is reset on the same database
	const newToken = "the-new-access-token"
	sum := sha256.Sum256([]byte(newToken))
	if err := f.store.ReplaceAccessToken(t.Context(), hex.EncodeToString(sum[:]), start); err != nil {
		t.Fatalf("replace access token: %v", err)
	}

	// Then the old cookie and the old token answer 401, and the new token signs in with 204
	if code := getWithCookie(t, f.server, "/api/session", cookie); code != http.StatusUnauthorized {
		t.Errorf("GET /api/session with the old cookie = %d, want 401", code)
	}
	if resp := signIn(t, f.server, `{"token":"`+accessToken+`"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("sign in with the old token = %d, want 401", resp.StatusCode)
	}
	if resp := signIn(t, f.server, `{"token":"`+newToken+`"}`); resp.StatusCode != http.StatusNoContent {
		t.Errorf("sign in with the new token = %d, want 204", resp.StatusCode)
	}
}
