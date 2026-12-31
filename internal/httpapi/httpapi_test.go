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
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/sqlite"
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
	store   *sqlite.Store
	clock   *clock
	events  *engine.Events
	// engine serves the router's retries; a test that runs work items fills in its definition, repos and home.
	engine *engine.Engine
}

// newRouter builds the real router for listen on a migrated database whose access token is accessToken, with 90 idle
// days.
func newRouter(t *testing.T, listen string) fixture {
	t.Helper()
	return newRouterWith(t, listen, testWorkItems)
}

func newRouterWith(t *testing.T, listen string, workItems httpapi.WorkItems) fixture {
	t.Helper()
	return newRouterPinging(t, listen, workItems, 0)
}

// newRouterPinging is newRouterWith whose work items stream pings after pingEvery of quiet, or after New's default
// when pingEvery is 0.
func newRouterPinging(t *testing.T, listen string, workItems httpapi.WorkItems, pingEvery time.Duration) fixture {
	t.Helper()
	return newRouterRunning(t, listen, workItems, pingEvery, runJobs)
}

// newRouterRunning is newRouterPinging whose engine's runner is started by run.
func newRouterRunning(t *testing.T, listen string, workItems httpapi.WorkItems, pingEvery time.Duration,
	run func(t *testing.T, eng *engine.Engine, work *runner.Work),
) fixture {
	t.Helper()
	s := sqlitetest.Open(t)
	sum := sha256.Sum256([]byte(accessToken))
	if err := s.SetAccessTokenHash(t.Context(), hex.EncodeToString(sum[:]), start); err != nil {
		t.Fatalf("set access token: %v", err)
	}
	c := &clock{t: start}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	events := &engine.Events{}
	work := &runner.Work{
		Home: t.TempDir(), Logger: logger, Now: c.now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
	// The gateway reaches each repo's place on GitHub at its clone's URL, which the tests set to a local stand-in.
	gw, err := gateway.NewCopies(gateway.CopiesConfig{Dir: t.TempDir(), URL: func(repo string) string {
		for _, clone := range work.Clones {
			if strings.EqualFold(clone.Repo, repo) {
				return clone.URL
			}
		}
		return ""
	}})
	if err != nil {
		t.Fatal(err)
	}
	eng := &engine.Engine{
		Store: s, Remote: copiesRemote{gw}, Logger: logger, Now: c.now,
		Events: events, Listen: listen,
	}
	works.Store(eng, work)
	t.Cleanup(func() { works.Delete(eng) })
	run(t, eng, work)
	h := httpapi.New(logger, s, events, listen, 90, c.now, workItems, eng, eng, eng)
	if pingEvery != 0 {
		h = httpapi.NewWithPingEvery(logger, s, events, listen, 90, c.now, workItems, eng, eng, eng, pingEvery)
	}
	return fixture{handler: h, listen: listen, store: s, clock: c, events: events, engine: eng}
}

// copiesRemote is the engine's Remote over the gateway's copies in this process, as the gateway carries out its jobs.
type copiesRemote struct{ copies *gateway.Copies }

func (c copiesRemote) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	return c.copies.Push(ctx, repo, runID, ref, branch, commit)
}

func (c copiesRemote) OriginDefaultBranch(ctx context.Context, repo string) (string, error) {
	return c.copies.DefaultBranch(ctx, repo)
}

func (c copiesRemote) GrantRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if err := c.copies.GrantRun(ctx, grant); err != nil {
		return "", err
	}
	return c.copies.RunAuthorization(grant.RunID), nil
}

func (c copiesRemote) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if err := c.copies.RenewRun(ctx, grant); err != nil {
		return "", err
	}
	return c.copies.RunAuthorization(grant.RunID), nil
}

func (c copiesRemote) EndRun(ctx context.Context, runID int64) error {
	return c.copies.EndRun(ctx, runID)
}

func (c copiesRemote) EndAllRuns(ctx context.Context, keep []int64) error {
	return c.copies.EndAllRuns(ctx, keep)
}

func (c copiesRemote) GrantRead(ctx context.Context, repo string, lifetime time.Duration) (string, string, error) {
	return c.copies.GrantRead(ctx, repo, lifetime)
}

func (c copiesRemote) EndRead(ctx context.Context, id string) error {
	return c.copies.EndRead(ctx, id)
}

// newServer serves the real router, built for the server's own address, through newRouter.
func newServer(t *testing.T) fixture {
	t.Helper()
	return newServerWith(t, testWorkItems)
}

func newServerWith(t *testing.T, workItems httpapi.WorkItems) fixture {
	t.Helper()
	return newServerPinging(t, workItems, 0)
}

// newServerPinging serves the real router through newRouterPinging.
func newServerPinging(t *testing.T, workItems httpapi.WorkItems, pingEvery time.Duration) fixture {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	f := newRouterPinging(t, server.Listener.Addr().String(), workItems, pingEvery)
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

func getContentType(t *testing.T, f fixture, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Content-Type")
}

func TestRouter_ServesTheClientIndexAtTheRoot(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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

var (
	linkTag  = regexp.MustCompile(`<link\b[^>]*>`)
	tagAttr  = regexp.MustCompile(`\b([a-z-]+)="([^"]*)"`)
	iconType = map[string]string{"/icon.svg": "image/svg+xml", "/icon-32.png": "image/png"}
)

func iconHrefs(html string) []string {
	var hrefs []string
	for _, tag := range linkTag.FindAllString(html, -1) {
		attrs := map[string]string{}
		for _, attr := range tagAttr.FindAllStringSubmatch(tag, -1) {
			attrs[attr[1]] = attr[2]
		}
		if attrs["rel"] == "icon" {
			hrefs = append(hrefs, attrs["href"])
		}
	}
	return hrefs
}

func TestRouter_ServesEachIconTheIndexLinksWithoutASession(t *testing.T) {
	t.Parallel()

	// Given the router, no session cookie, and the icons the index links
	server := newServer(t)
	_, index := get(t, server, "/")
	hrefs := iconHrefs(index)
	slices.Sort(hrefs)
	want := slices.Sorted(maps.Keys(iconType))
	if diff := cmp.Diff(want, hrefs); diff != "" {
		t.Fatalf("index icon links (-want +got):\n%s", diff)
	}

	for _, href := range hrefs {
		t.Run(href, func(t *testing.T) {
			t.Parallel()

			// When getting the icon
			code, got := getContentType(t, server, href)

			// Then it answers 200 with the icon's Content-Type
			if code != http.StatusOK {
				t.Errorf("GET %s = %d, want 200", href, code)
			}
			if got != iconType[href] {
				t.Errorf("GET %s Content-Type = %q, want %q", href, got, iconType[href])
			}
		})
	}
}

func TestRouter_AnswersNotFoundForAMissingIconWithoutASession(t *testing.T) {
	t.Parallel()

	// Given the router and no session cookie
	server := newServer(t)

	// When getting an icon path the client doesn't have
	code, _ := get(t, server, "/missing-icon.svg")

	// Then it answers 404
	if code != http.StatusNotFound {
		t.Errorf("GET /missing-icon.svg = %d, want 404", code)
	}
}

func TestSignIn_RightTokenSetsAStrictHTTPOnlyCookieThatOpensTheSession(t *testing.T) {
	t.Parallel()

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
	t.Parallel()
	for name, body := range map[string]string{
		"wrong token":    `{"token":"not-the-token"}`,
		"malformed body": `{"token":`,
		"empty body":     ``,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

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
	t.Parallel()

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
	t.Parallel()
	for _, tc := range []struct {
		days int
		want int
	}{
		{days: 89, want: http.StatusNoContent},
		{days: 90, want: http.StatusUnauthorized},
	} {
		t.Run(strconv.Itoa(tc.days), func(t *testing.T) {
			t.Parallel()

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
	t.Parallel()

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
	t.Parallel()
	for _, cookie := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{name: "no cookie"},
		{name: "unknown cookie", cookie: &http.Cookie{Name: httpapi.SessionCookie, Value: "unknown"}},
	} {
		for _, path := range []string{"/api/session", "/api/work-items", "/api/usage", "/api/activity", "/api/"} {
			t.Run(cookie.name+" "+path, func(t *testing.T) {
				t.Parallel()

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

func failFiveTimes(t *testing.T, f fixture) {
	t.Helper()
	for i := range 5 {
		resp := signInFrom(t, f, "192.0.2.7", "wrong-token")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong token %d = %d, want 401", i+1, resp.StatusCode)
		}
	}
}

func TestSignIn_SixthWrongTokenFromOneAddressAnswers429WithTheMinutesLeft(t *testing.T) {
	t.Parallel()

	// Given five wrong tokens from one address, each answered 401
	f := newServer(t)
	failFiveTimes(t, f)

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
	t.Parallel()

	// Given an address locked by five wrong tokens
	f := newServer(t)
	failFiveTimes(t, f)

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
	t.Parallel()

	// Given an address locked by five wrong tokens, and 15 minutes passed since
	f := newServer(t)
	failFiveTimes(t, f)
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
	t.Parallel()

	// Given an address locked by five wrong tokens
	f := newServer(t)
	failFiveTimes(t, f)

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
	t.Parallel()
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
			t.Parallel()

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
	t.Parallel()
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
			t.Parallel()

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
	OpenedBy       string            `json:"openedBy,omitempty"`
	OpenedAt       string            `json:"openedAt,omitempty"`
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
	WaitingServer  string            `json:"waitingServer,omitempty"`
	ReviewerSilent string            `json:"reviewerSilent,omitempty"`
	PR             *prWire           `json:"pr,omitempty"`
	PullRequests   []pullRequestWire `json:"pullRequests,omitempty"`
	AskingStation  string            `json:"askingStation,omitempty"`
	Replied        bool              `json:"replied,omitempty"`
	FailReason     string            `json:"failReason,omitempty"`
	AgentNumber    int               `json:"agentNumber,omitempty"`
	SpawnStations  []string          `json:"spawnStations,omitempty"`
}

type pullRequestWire struct {
	Number    int              `json:"number"`
	URL       string           `json:"url"`
	Title     string           `json:"title"`
	Merged    bool             `json:"merged"`
	Spec      bool             `json:"spec"`
	Additions *int             `json:"additions,omitempty"`
	Deletions *int             `json:"deletions,omitempty"`
	Reviews   []map[string]any `json:"reviews,omitempty"`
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
	Jira         gitHubWire     `json:"jira"`
	// UnreadableRepos is a pointer so that a missing or null field differs from [].
	UnreadableRepos *[]string `json:"unreadableRepos"`
}

func getWorkItems(t *testing.T, f fixture) (int, string) {
	t.Helper()
	return getWorkItemsAt(t, f, "/api/work-items")
}

// getWorkItemsAt gets path, a GET /api/work-items with its query, with a session.
func getWorkItemsAt(t *testing.T, f fixture, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.server.URL+path, nil)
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

func insertWorkItem(t *testing.T, s *sqlite.Store, w factory.WorkItem) {
	t.Helper()
	if _, err := s.InsertWorkItem(t.Context(), w); err != nil {
		t.Fatalf("insert work item: %v", err)
	}
}

func TestListWorkItems_AnswersTheStoredItemsNewestFirstWithReposLabelAndGitHub(t *testing.T) {
	t.Parallel()

	// Given a session and two stored work items of factory gizmo, admitted 10 and 5 minutes before now
	f := newServer(t)
	older := start.Add(-10 * time.Minute)
	newer := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: older.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Older", Body: "b",
		Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/gadgets",
		Ticket: github.Ticket("acme/gadgets", github.Issue{
			Number: 3, Author: "octocat", CreatedAt: newer.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Newer", Body: "b",
		Station: "review", CreatedAt: newer,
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
				ID: "G-2", Issue: 3, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:55:00Z", Title: "Newer", Repo: "acme/gadgets", Factory: "gizmo", Station: "review", Status: "running",
				StartedAt: "2026-12-16T08:55:00Z", ElapsedSeconds: &elapsedNewer,
			},
			{
				ID: "G-1", Issue: 7, OpenedBy: "octocat", OpenedAt: "2026-12-16T07:50:00Z", Title: "Older", Repo: "acme/widgets", Factory: "gizmo", Station: "implement", Status: "running",
				StartedAt: "2026-12-16T08:50:00Z", ElapsedSeconds: &elapsedOlder,
			},
		},
		Repos:           []string{"acme/widgets", "acme/gadgets"},
		FactoryLabel:    "factory:gizmo",
		TriggerLabel:    "ready",
		GitHub:          gitHubWire{OK: true},
		Jira:            gitHubWire{OK: true},
		UnreadableRepos: &[]string{},
	}
	if diff := cmp.Diff(want, decodeWorkItems(t, body)); diff != "" {
		t.Errorf("work items (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersTheUnreadableRepos(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		unreadable func() []string
		want       string
	}{
		{name: "one unreadable", unreadable: func() []string { return []string{"example/example"} }, want: `["example/example"]`},
		{name: "none", unreadable: func() []string { return nil }, want: `[]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Given a session and a router told which repos GitHub answered 404 for
			workItems := testWorkItems
			workItems.UnreadableRepos = tc.unreadable
			f := newServerWith(t, workItems)

			// When getting the work items
			code, body := getWorkItems(t, f)

			// Then unreadableRepos names them, as [] when there are none
			if code != http.StatusOK {
				t.Fatalf("GET /api/work-items = %d %q, want 200", code, body)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(body), &raw); err != nil {
				t.Fatalf("decode %q: %v", body, err)
			}
			if got := string(raw["unreadableRepos"]); got != tc.want {
				t.Errorf("unreadableRepos = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestListWorkItems_AnswersAnEmptyItemsArrayWhenNoneAreStored(t *testing.T) {
	t.Parallel()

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
		Definition: definition.Fixed(factory.Definition{Factories: []factory.Factory{{
			Key: "gizmo", Letter: "G",
			Stations: []factory.Station{{Name: "implement", StartsOn: factory.StartsOn{Label: "ready"}}},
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
	poller.Tracker = github.IssueTracker{Client: &github.Client{BaseURL: gh.URL, HTTP: gh.Client(), Tokens: tokens}}
	poller.Trust = github.NewTrust("factory-bot", nil)
	poller.Store = f.store
	return pollingServer{fixture: f, poller: poller, github: fake}
}

func TestListWorkItems_KeepsTheItemsAndAnswersTheGitHubErrorAfterARefusedPoll(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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

func TestListWorkItems_ShowsTheJiraPollersProblemBesideGitHub(t *testing.T) {
	t.Parallel()

	// Given a Jira poller whose last poll found the gateway's Jira access refused
	workItems := testWorkItems
	workItems.Jira = func() httpapi.GitHubStatus {
		return httpapi.GitHubStatusOf(&workitem.GitHubProblem{Tool: "JIRA_AUTHORIZATION", Fix: "set JIRA_AUTHORIZATION"})
	}
	f := newServerWith(t, workItems)

	// When getting the work items
	_, body := getWorkItems(t, f)

	// Then jira carries that tool and fix, and github stays ok
	got := decodeWorkItems(t, body)
	want := struct{ GitHub, Jira gitHubWire }{
		GitHub: gitHubWire{OK: true},
		Jira:   gitHubWire{Error: &gitHubError{Tool: "JIRA_AUTHORIZATION", Fix: "set JIRA_AUTHORIZATION"}},
	}
	if diff := cmp.Diff(want, struct{ GitHub, Jira gitHubWire }{got.GitHub, got.Jira}); diff != "" {
		t.Errorf("status (-want +got):\n%s", diff)
	}
}

func TestListWorkItems_AnswersJiraOKWhenTheJiraPollerHasNoProblem(t *testing.T) {
	t.Parallel()

	// Given a Jira poller whose last poll read Jira
	workItems := testWorkItems
	workItems.Jira = func() httpapi.GitHubStatus { return httpapi.GitHubStatusOf(nil) }
	f := newServerWith(t, workItems)

	// When getting the work items
	_, body := getWorkItems(t, f)

	// Then jira is {"ok": true} with no error key
	var raw struct {
		Jira json.RawMessage `json:"jira"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if got := string(raw.Jira); got != `{"ok":true}` {
		t.Errorf("jira = %s, want {\"ok\":true}", got)
	}
}

func TestListWorkItems_NamesEachItemsFactory(t *testing.T) {
	t.Parallel()

	// Given a session, a work item of factory gizmo and a newer one of factory sprocket
	f := newServer(t)
	older := start.Add(-10 * time.Minute)
	newer := start.Add(-5 * time.Minute)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 7, Author: "octocat", CreatedAt: older.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Older", Body: "b",
		Station: "implement", CreatedAt: older,
	})
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "sprocket", Letter: "S", Repo: "acme/widgets",
		Ticket: github.Ticket("acme/widgets", github.Issue{
			Number: 8, Author: "octocat", CreatedAt: newer.Add(-time.Hour),
		}, factory.InProgress),
		Title: "Newer", Body: "b",
		Station: "review", CreatedAt: newer,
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

// runJobs runs the runner's Local on work, taking eng's turns as jobs as the binary does, until the test ends; it
// returns once the runner has announced itself.
func runJobs(t *testing.T, eng *engine.Engine, work *runner.Work) {
	t.Helper()
	runJobsOf(t, eng, work)
}

// runJobsOf is runJobs taking the turns of jobs.
func runJobsOf(t *testing.T, jobs runner.Jobs, work *runner.Work) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)
	announcing := allAvailable{Jobs: jobs, announced: make(chan struct{})}
	go func() { done <- (&runner.Local{Jobs: announcing, Work: work}).Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run jobs: %v", err)
		}
	})
	select {
	case <-announcing.announced:
	case err := <-done:
		t.Fatalf("the runner ended before it announced itself: %v", err)
	}
}

// allAvailable are Jobs that close announced once their one announcement was taken. They announce every provider
// available: the tests set the agents' programs after the runner started, and a turn whose program is missing fails
// at its start.
type allAvailable struct {
	runner.Jobs
	announced chan struct{}
}

func (a allAvailable) Announce(ctx context.Context, holder string, announcement runner.Announcement) error {
	announcement.Unavailable = nil
	err := a.Jobs.Announce(ctx, holder, announcement)
	if err == nil {
		close(a.announced)
	}
	return err
}

// works holds the *runner.Work of each engine newRouterPinging made, which its runner works on.
var works sync.Map

// workOf is the Work of eng's runner.
func workOf(t *testing.T, eng *engine.Engine) *runner.Work {
	t.Helper()
	v, _ := works.Load(eng)
	w, ok := v.(*runner.Work)
	if !ok {
		t.Fatal("the engine has no Work set")
	}
	return w
}

// serveRepos makes clones the only repos eng's runs work on and its runner has clones of.
func serveRepos(t *testing.T, eng *engine.Engine, clones ...runner.Clone) {
	t.Helper()
	work := workOf(t, eng)
	work.Clones = clones
	eng.Repos = work.Repos()
}

func TestWorkItems_ShowAWorkItemWithoutARepoWithAnEmptyRepo(t *testing.T) {
	t.Parallel()

	// Given a session and G-1 stored without a repo or an issue
	f := newServer(t)
	insertWorkItem(t, f.store, factory.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "",
		Title: "Tidy the docs", Body: "b",
		Station: "implement", CreatedAt: start.Add(-5 * time.Minute),
	})

	// When getting the work items and G-1
	listCode, listBody := getWorkItems(t, f)
	detailCode, detailBody := getAuthed(t, f, "/api/work-items/G-1")

	// Then both answer 200 and show G-1 with repo ""
	if listCode != http.StatusOK {
		t.Fatalf("GET /api/work-items = %d %q, want 200", listCode, listBody)
	}
	items := decodeWorkItems(t, listBody).Items
	if len(items) != 1 || items[0].ID != "G-1" || items[0].Repo != "" {
		t.Errorf("items = %+v, want G-1 with repo \"\"", items)
	}
	if detailCode != http.StatusOK {
		t.Fatalf("GET /api/work-items/G-1 = %d %q, want 200", detailCode, detailBody)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(detailBody), &raw); err != nil {
		t.Fatalf("decode %q: %v", detailBody, err)
	}
	if got := string(raw["repo"]); got != `""` {
		t.Errorf("detail repo = %s, want \"\"", got)
	}
}
