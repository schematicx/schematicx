package httpapi_test

import (
	"context"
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

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/store"
	"github.com/schematicx/schematicx/internal/usage"
	"github.com/schematicx/schematicx/internal/workitem"
)

const accessToken = "the-access-token"

var start = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

var testWorkItems = httpapi.WorkItems{
	Repos:         []string{"acme/widgets", "acme/gadgets"},
	TriggerLabels: func() (string, string) { return "factory:gizmo", "ready" },
	GitHub:        func() httpapi.GitHubStatus { return httpapi.GitHubStatus{OK: true} },
}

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
	events  *run.Events
	// runner serves the router's retries; a test that runs work items fills in its definition, repos and home.
	runner *run.Runner
}

// newRouter builds the real router for listen on a migrated database whose access token is accessToken, with 90 idle
// days.
func newRouter(t *testing.T, listen string) fixture {
	t.Helper()
	return newRouterWith(t, listen, testWorkItems)
}

func newRouterWith(t *testing.T, listen string, workItems httpapi.WorkItems) fixture {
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
	events := &run.Events{}
	runner := &run.Runner{Store: s, Logger: logger, Now: c.now, Events: events, Listen: listen}
	h := httpapi.New(logger, s, events, listen, 90, c.now, workItems, runner, runner, runner)
	return fixture{handler: h, listen: listen, store: s, clock: c, events: events, runner: runner}
}

// newServer serves the real router, built for the server's own address, through newRouter.
func newServer(t *testing.T) fixture {
	t.Helper()
	return newServerWith(t, testWorkItems)
}

func newServerWith(t *testing.T, workItems httpapi.WorkItems) fixture {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	f := newRouterWith(t, server.Listener.Addr().String(), workItems)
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
		for _, path := range []string{"/api/session", "/api/work-items", "/api/usage", "/api/activity", "/api/"} {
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
		{"head with a foreign origin", http.MethodHead, "/", "127.0.0.1:4600", "http://evil.example", http.StatusForbidden},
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

func TestRouter_AcceptsLoopbackHostsOnlyWhenTheListenHostIsAWildcardOrLoopback(t *testing.T) {
	const right = `{"token":"` + accessToken + `"}`
	for _, tc := range []struct {
		name   string
		listen string
		method string
		host   string
		origin string
		want   int
	}{
		{"ipv4 loopback on a dual-stack wildcard", "[::]:4600", http.MethodGet, "127.0.0.1:4600", "", http.StatusOK},
		{"ipv6 loopback on a dual-stack wildcard", "[::]:4600", http.MethodGet, "[::1]:4600", "", http.StatusOK},
		{"localhost on a dual-stack wildcard", "[::]:4600", http.MethodGet, "localhost:4600", "", http.StatusOK},
		{"ipv4 loopback on an ipv4 wildcard", "0.0.0.0:4600", http.MethodGet, "127.0.0.1:4600", "", http.StatusOK},
		{"ipv6 loopback on an ipv4 wildcard", "0.0.0.0:4600", http.MethodGet, "[::1]:4600", "", http.StatusOK},
		{"localhost on an ipv4 wildcard", "0.0.0.0:4600", http.MethodGet, "localhost:4600", "", http.StatusOK},
		{"ipv6 loopback on an ipv4 loopback listen", "127.0.0.1:4600", http.MethodGet, "[::1]:4600", "", http.StatusOK},
		{"other 127/8 address on a wildcard", "0.0.0.0:4600", http.MethodGet, "127.1.2.3:4600", "", http.StatusOK},
		{"other 127/8 address on another port", "0.0.0.0:4600", http.MethodGet, "127.1.2.3:9999", "", http.StatusForbidden},
		{"loopback on another port", "[::]:4600", http.MethodGet, "127.0.0.1:9999", "", http.StatusForbidden},
		{"foreign host on a wildcard", "[::]:4600", http.MethodGet, "evil.example:4600", "", http.StatusForbidden},
		{"loopback on a specific lan listen", "192.168.1.5:4600", http.MethodGet, "127.0.0.1:4600", "", http.StatusForbidden},
		{
			"sign-in from a loopback origin on a wildcard", "[::]:4600", http.MethodPost, "127.0.0.1:4600",
			"http://127.0.0.1:4600", http.StatusNoContent,
		},
		{
			"sign-in from a foreign origin on a wildcard", "[::]:4600", http.MethodPost, "127.0.0.1:4600",
			"http://evil.example:4600", http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the router listening on the case's address
			f := newRouter(t, tc.listen)

			// When a request arrives with the case's Host and Origin, carrying the right token when it posts
			path, body := "/", io.Reader(nil)
			if tc.method == http.MethodPost {
				path, body = "/api/session", strings.NewReader(right)
			}
			req := httptest.NewRequestWithContext(t.Context(), tc.method, path, body)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			resp := rec.Result()
			_ = resp.Body.Close()

			// Then it answers the case's status
			if resp.StatusCode != tc.want {
				t.Errorf("listen %s: %s with Host %q and Origin %q = %d, want %d",
					tc.listen, tc.method, tc.host, tc.origin, resp.StatusCode, tc.want)
			}
		})
	}
}

type workItemWire struct {
	ID             string            `json:"id"`
	Issue          int               `json:"issue"`
	ScheduledBy    string            `json:"scheduledBy,omitempty"`
	Title          string            `json:"title"`
	Repo           string            `json:"repo"`
	Factory        string            `json:"factory"`
	Station        string            `json:"station"`
	Status         string            `json:"status"`
	StartedAt      string            `json:"startedAt"`
	ElapsedSeconds *int              `json:"elapsedSeconds,omitempty"`
	WaitingOn      string            `json:"waitingOn,omitempty"`
	WaitingFor     string            `json:"waitingFor,omitempty"`
	WaitingPR      int               `json:"waitingPr,omitempty"`
	PR             *prWire           `json:"pr,omitempty"`
	PullRequests   []pullRequestWire `json:"pullRequests,omitempty"`
	AskingStation  string            `json:"askingStation,omitempty"`
	Replied        bool              `json:"replied,omitempty"`
	FailReason     string            `json:"failReason,omitempty"`
	AgentNumber    int               `json:"agentNumber,omitempty"`
	SpawnStations  []string          `json:"spawnStations,omitempty"`
}

type pullRequestWire struct {
	Number    int    `json:"number"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	Merged    bool   `json:"merged"`
	Spec      bool   `json:"spec"`
	Additions *int   `json:"additions,omitempty"`
	Deletions *int   `json:"deletions,omitempty"`
}

type gitHubError struct {
	Tool string `json:"tool"`
	Fix  string `json:"fix"`
}

type gitHubWire struct {
	OK    bool         `json:"ok"`
	Error *gitHubError `json:"error,omitempty"`
}

// workItemsResponse mirrors WorkItemsResponse in web/src/types.ts.
type workItemsResponse struct {
	Items        []workItemWire `json:"items"`
	Repos        []string       `json:"repos"`
	FactoryLabel string         `json:"factoryLabel"`
	TriggerLabel string         `json:"triggerLabel"`
	GitHub       gitHubWire     `json:"github"`
}

func getWorkItems(t *testing.T, f fixture) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+"/api/work-items", nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, f.server)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /api/work-items: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET /api/work-items: %v", err)
	}
	return resp.StatusCode, string(body)
}

func decodeWorkItems(t *testing.T, body string) workItemsResponse {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	var got workItemsResponse
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return got
}

func insertWorkItem(t *testing.T, s *store.Store, w workitem.WorkItem) {
	t.Helper()
	if _, err := s.InsertWorkItem(t.Context(), w); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
}

func TestListWorkItems_AnswersTheStoredItemsNewestFirstWithReposLabelAndGitHub(t *testing.T) {
	// Given a session and two stored work items of factory gizmo, admitted 10 and 5 minutes before now
	f := newServer(t)
	older := start.Add(-10 * time.Minute)
	newer := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Older", Body: "b", Author: "octocat",
		IssueCreatedAt: older.Add(-time.Hour), Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets", Issue: 3, Title: "Newer", Body: "b", Author: "octocat",
		IssueCreatedAt: newer.Add(-time.Hour), Station: "review", CreatedAt: newer,
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then it answers 200 with both items newest first, the repos, the factory and trigger labels and GitHub ok
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	elapsedNewer, elapsedOlder := 300, 600
	want := workItemsResponse{
		Items: []workItemWire{
			{
				ID: "G-2", Issue: 3, Title: "Newer", Repo: "acme/gadgets", Factory: "gizmo", Station: "review", Status: "running",
				StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: &elapsedNewer,
			},
			{
				ID: "G-1", Issue: 7, Title: "Older", Repo: "acme/widgets", Factory: "gizmo", Station: "implement", Status: "running",
				StartedAt: "2026-12-16T08:50:00Z", ElapsedSeconds: &elapsedOlder,
			},
		},
		Repos:        []string{"acme/widgets", "acme/gadgets"},
		FactoryLabel: "factory:gizmo",
		TriggerLabel: "ready",
		GitHub:       gitHubWire{OK: true},
	}
	if diff := cmp.Diff(want, decodeWorkItems(t, body)); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersEachItemsFactoryAndItsPROnlyWhenItHasOne(t *testing.T) {
	// Given G-1 of factory gizmo with PR #12 stored, and G-2 without a PR
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets", Issue: 3, Title: "No PR", Body: "b", Author: "octocat",
		IssueCreatedAt: start.Add(-time.Hour), Station: "implement", CreatedAt: start.Add(-time.Minute),
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 answers factory gizmo and its PR, and G-2 answers factory gizmo and no pr key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	type shown struct{ ID, Factory, PR string }
	var shownItems []shown
	for _, item := range got.Items {
		shownItems = append(shownItems, shown{
			ID: string(item["id"]), Factory: string(item["factory"]), PR: string(item["pr"]),
		})
	}
	want := []shown{
		{ID: `"G-2"`, Factory: `"gizmo"`},
		{ID: `"G-1"`, Factory: `"gizmo"`, PR: `{"number":12,"url":"https://github.com/acme/widgets/pull/12"}`},
	}
	if diff := cmp.Diff(want, shownItems); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_SendsThePullRequestsTitleAndSize(t *testing.T) {
	// Given G-1 with PR #12 read from GitHub as Fix crash, +214 -38, and G-2 without a PR
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	additions, deletions := 214, 38
	if err := f.store.SetPullRequestDetails(t.Context(), runID, "Fix crash", &additions, &deletions); err != nil {
		t.Fatalf("set PR details: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets", Issue: 3, Title: "No PR", Body: "b", Author: "octocat",
		IssueCreatedAt: start.Add(-time.Hour), Station: "implement", CreatedAt: start.Add(-time.Minute),
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1 sends its one PR with title and size, not a spec PR, and G-2 has no pullRequests key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	type shown struct {
		ID           string
		PullRequests string
		HasKey       bool
	}
	var shownItems []shown
	for _, item := range got.Items {
		prs, ok := item["pullRequests"]
		shownItems = append(shownItems, shown{ID: string(item["id"]), PullRequests: string(prs), HasKey: ok})
	}
	want := []shown{
		{ID: `"G-2"`},
		{ID: `"G-1"`, HasKey: true, PullRequests: `[{"number":12,"url":"https://github.com/acme/widgets/pull/12",` +
			`"title":"Fix crash","merged":false,"spec":false,"additions":214,"deletions":38}]`},
	}
	if diff := cmp.Diff(want, shownItems); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersMergedOnlyForAPRRecordedAsMerged(t *testing.T) {
	// Given G-1 with PR #12 recorded as merged, and G-2 with PR #4 that is not recorded
	f := newServer(t)
	runID := insertRunningRun(t, f)
	if err := f.store.SetPullRequest(t.Context(), runID, 12, "https://github.com/acme/widgets/pull/12"); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	if err := f.store.RecordPullRequestSize(t.Context(), usage.PullRequestSize{
		Repo: "acme/widgets", Number: 12, MergeCommit: "abc", Title: "Widgets", MergedAt: start, ChangedLines: 3,
	}); err != nil {
		t.Fatalf("record size: %v", err)
	}
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 3, Title: "Open", Body: "b", Author: "octocat",
		IssueCreatedAt: start.Add(-time.Hour), Station: "implement", CreatedAt: start.Add(-time.Minute),
	})
	otherRun, _, err := f.store.StartRun(t.Context(), "G", 2, start.Add(-time.Minute),
		entry(t, run.KindIssue, run.IssueData{Title: "Open"}, start.Add(-time.Minute)))
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := f.store.SetPullRequest(t.Context(), otherRun, 4, "https://github.com/acme/widgets/pull/4"); err != nil {
		t.Fatalf("set PR: %v", err)
	}

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then G-1's pr answers merged true and G-2's pr has no merged
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var got struct {
		Items []struct {
			ID string                     `json:"id"`
			PR map[string]json.RawMessage `json:"pr"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	merged := map[string]string{}
	for _, item := range got.Items {
		merged[item.ID] = string(item.PR["merged"])
	}
	want := map[string]string{"G-1": "true", "G-2": ""}
	if diff := cmp.Diff(want, merged); diff != "" {
		t.Errorf("merged by item (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersAnEmptyItemsArrayWhenNoneAreStored(t *testing.T) {
	// Given a session and no stored work items
	f := newServer(t)

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then it answers 200 with "items": [] rather than null
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if got := string(raw["items"]); got != "[]" {
		t.Errorf("items = %s, want []", got)
	}
}

// refusableGitHub serves acme/widgets#7 labelled factory:gizmo and ready, both added by factory-bot, or answers 401
// once refuse is set.
type refusableGitHub struct {
	mu     sync.Mutex
	refuse bool
}

func (g *refusableGitHub) setRefuse(refuse bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuse = refuse
}

func (g *refusableGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	refuse := g.refuse
	g.mu.Unlock()
	if refuse {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/events") {
		events := []map[string]any{}
		for _, label := range []string{"factory:gizmo", "ready"} {
			events = append(events, map[string]any{
				"event": "labeled", "label": map[string]any{"name": label}, "actor": map[string]any{"login": "factory-bot"},
				"created_at": "2026-12-16T08:00:00Z",
			})
		}
		_ = json.NewEncoder(w).Encode(events)
		return
	}
	_ = json.NewEncoder(w).Encode([]map[string]any{{
		"number": 7, "title": "Seven", "body": "b", "created_at": "2026-12-16T08:00:00Z",
		"user":   map[string]any{"login": "octocat"},
		"labels": []map[string]any{{"name": "factory:gizmo"}, {"name": "ready"}},
	}})
}

type pollingServer struct {
	fixture
	poller *workitem.Poller
	github *refusableGitHub
}

// newPollingServer serves the real router with a poller over acme/widgets reading a refusableGitHub with a gh token.
func newPollingServer(t *testing.T) pollingServer {
	t.Helper()
	fake := &refusableGitHub{}
	gh := httptest.NewServer(fake)
	t.Cleanup(gh.Close)
	poller := &workitem.Poller{
		Definition: definition.Fixed(definition.Definition{Factories: []definition.Factory{{
			Key: "gizmo", Letter: "G",
			Stations: []definition.Station{{Name: "implement", StartsOn: definition.StartsOn{Label: "ready"}}},
		}}}),
		Repos:  []string{"acme/widgets"},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:    func() time.Time { return start },
	}
	workItems := testWorkItems
	workItems.GitHub = func() httpapi.GitHubStatus { return httpapi.GitHubStatusOf(poller.Problem()) }
	f := newServerWith(t, workItems)
	tokens := github.EnvOrGH{
		LookupEnv: func(string) (string, bool) { return "", false },
		GHToken:   func(context.Context) ([]byte, error) { return []byte("from-gh\n"), nil },
	}
	poller.Issues = &github.Client{BaseURL: gh.URL, HTTP: gh.Client(), Tokens: tokens}
	poller.Trust = github.NewTrust("factory-bot", nil)
	poller.Store = f.store
	return pollingServer{fixture: f, poller: poller, github: fake}
}

func TestListWorkItems_KeepsTheItemsAndAnswersTheGitHubErrorAfterARefusedPoll(t *testing.T) {
	// Given a poll that admitted acme/widgets#7, then a poll GitHub answered 401
	f := newPollingServer(t)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.github.setRefuse(true)
	if err := f.poller.PollOnce(t.Context()); err == nil {
		t.Fatal("second PollOnce error = nil, want the 401")
	}

	// When getting the work items
	code, body := getWorkItems(t, f.fixture)

	// Then the item is still listed and github is not ok, naming gh and gh auth login
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	got := decodeWorkItems(t, body)
	if len(got.Items) != 1 || got.Items[0].Issue != 7 {
		t.Errorf("items = %+v, want acme/widgets#7", got.Items)
	}
	want := gitHubWire{OK: false, Error: &gitHubError{Tool: "gh", Fix: "gh auth login"}}
	if diff := cmp.Diff(want, got.GitHub); diff != "" {
		t.Errorf("github (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersGitHubOKWithoutAnErrorKeyAfterALaterSuccessfulPoll(t *testing.T) {
	// Given a poll GitHub answered 401, then a poll it answered
	f := newPollingServer(t)
	f.github.setRefuse(true)
	_ = f.poller.PollOnce(t.Context())
	f.github.setRefuse(false)
	if err := f.poller.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	// When getting the work items
	_, body := getWorkItems(t, f.fixture)

	// Then github is {"ok": true} with no error key
	var raw struct {
		GitHub json.RawMessage `json:"github"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if got := string(raw.GitHub); got != `{"ok":true}` {
		t.Errorf("github = %s, want {\"ok\":true}", got)
	}
}

func TestListWorkItems_NamesEachItemsFactory(t *testing.T) {
	// Given a session, a work item of factory gizmo and a newer one of factory sprocket
	f := newServer(t)
	older := start.Add(-10 * time.Minute)
	newer := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Issue: 7, Title: "Older", Body: "b", Author: "octocat",
		IssueCreatedAt: older.Add(-time.Hour), Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, workitem.WorkItem{
		Factory: "sprocket", Letter: "S", Repo: "acme/widgets", Issue: 8, Title: "Newer", Body: "b", Author: "octocat",
		IssueCreatedAt: newer.Add(-time.Hour), Station: "review", CreatedAt: newer,
	})

	// When getting the work items
	code, body := getWorkItems(t, f)

	// Then each item names its own factory's key
	if code != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
	}
	got := map[string]string{}
	for _, item := range decodeWorkItems(t, body).Items {
		got[item.ID] = item.Factory
	}
	want := map[string]string{"S-1": "sprocket", "G-1": "gizmo"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("factory by id (-want +got):\n%s", diff)
	}
}
