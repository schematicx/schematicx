package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/mcpauth/mcpauthtest"
	"github.com/schematicx/schematicx/internal/sqlite/sqlitetest"
)

// syncBuffer is a bytes.Buffer that a command writes to while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// connectFixture is a running engine on a home whose config.yaml has the MCP server notes, reached at a URL and
// signed in to through oauth, and whose minimal station answer uses its tool search.
type connectFixture struct {
	home, base, token string
	oauth             *mcpauthtest.Server
	// logs is everything the engine logged.
	logs *syncBuffer
	// admit makes the fake GitHub list issue 7, which then runs as M-1.
	admit *atomic.Bool
}

func connectHome(t *testing.T) connectFixture {
	t.Helper()
	f := connectFixture{
		home: t.TempDir(), oauth: mcpauthtest.New(t, mcpauthtest.Options{}), logs: &syncBuffer{},
		admit: &atomic.Bool{},
	}
	f.token = tokenLine.FindString(mustInit(t, "--home", f.home, "--repo", gitClone(t), "--github", "acme/widgets", "--yes"))
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var definition string
	rewriteConfig(t, f.home, func(c *config.Config) {
		c.Listen = listener.Addr().String()
		c.MCPServers = map[string]config.MCPServer{"notes": {URL: f.oauth.MCPURL}}
		definition = c.Definition
	})
	station := "---\nstarts_on: { label: ready }\nnext: end\ntools: [notes/search]\n---\nSearch the notes.\n"
	if err := os.WriteFile(filepath.Join(definition, "factories", "minimal", "stations", "answer.md"),
		[]byte(station), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if !f.admit.Load() || r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Find notes","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	}))
	t.Cleanup(fakeGitHub.Close)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	opts := startOptions{
		gitHubGitURL: cloneOrigin, home: f.home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")},
		pollInterval: 10 * time.Millisecond,
	}
	logger := slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	go func() {
		defer close(done)
		serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil }, f.logs, f.logs, logger)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	f.base = "http://" + listener.Addr().String()
	return f
}

// connecting is a running `schematicx mcp connect`.
type connecting struct {
	stdout, stderr *syncBuffer
	done           chan int
}

func startConnect(t *testing.T, home string) connecting {
	t.Helper()
	c := connecting{stdout: &syncBuffer{}, stderr: &syncBuffer{}, done: make(chan int, 1)}
	go func() {
		c.done <- run([]string{"mcp", "connect", "notes", "--home", home}, strings.NewReader(""), c.stdout, c.stderr,
			slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	return c
}

// authorizeURL is the authorize address connect printed, once it has.
func (c connecting) authorizeURL(t *testing.T) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		for line := range strings.Lines(c.stdout.String()) {
			if strings.Contains(line, "/authorize?") {
				return strings.TrimSpace(line)
			}
		}
		select {
		case code := <-c.done:
			t.Fatalf("connect = %d before printing an address, stderr %q", code, c.stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("connect printed no authorize address; stdout %q", c.stdout.String())
		}
	}
}

func (c connecting) wait(t *testing.T) int {
	t.Helper()
	select {
	case code := <-c.done:
		return code
	case <-time.After(20 * time.Second):
		t.Fatalf("connect did not end; stdout %q", c.stdout.String())
		return 0
	}
}

// fastSignIn makes connect look for the code every 10ms and give up after lifetime.
func fastSignIn(t *testing.T, lifetime time.Duration) {
	t.Helper()
	poll, life := signInPollEvery, signInLifetime
	signInPollEvery, signInLifetime = 10*time.Millisecond, lifetime
	t.Cleanup(func() { signInPollEvery, signInLifetime = poll, life })
}

func withQuery(t *testing.T, raw, key, value string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

func accessFile(home string) string { return filepath.Join(home, "mcp-access", "notes.json") }

func assertNoAccessFile(t *testing.T, home string) {
	t.Helper()
	if _, err := os.Stat(accessFile(home)); err == nil {
		t.Errorf("%s exists, want no access stored", accessFile(home))
	}
}

// sqliteText is every row of every table of the home's database, as text.
func sqliteText(t *testing.T, home string) string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "schematicx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	tables := tableNames(t, db)
	var text strings.Builder
	for _, table := range tables {
		text.WriteString(tableText(t, db, table))
	}
	return text.String()
}

func tableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return tables
}

func tableText(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	//nolint:gosec // table is a name sqlite_master gave, not input
	rows, err := db.QueryContext(t.Context(), `SELECT * FROM "`+table+`"`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		for _, v := range values {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			fmt.Fprintf(&text, "%v\t", v)
		}
		text.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return text.String()
}

func TestMCPConnect_SignsInThroughTheBrowserAndAStationsRunCallsTheServerWithTheAccess(t *testing.T) {
	// Given a running engine whose station uses notes/search, and a claude that records its environment, arguments
	// and MCP config, calls notes__search and finishes
	f := connectHome(t)
	fastSignIn(t, time.Minute)
	record := t.TempDir()
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"env > '"+record+"/env'\nprintf '%s\\n' \"$@\" > '"+record+"/args'\n"+
		"[ -f \"$mcp_config\" ] && cat \"$mcp_config\" > '"+record+"/mcp_config'\n"+
		"tool notes__search '{}' '"+record+"/answer'; finish_ok; cat '"+stream+"'")

	// When running mcp connect, the browser signing in at the printed address and coming back to the engine, and then
	// issue 7 running as M-1
	c := startConnect(t, f.home)
	authorize := c.authorizeURL(t)
	status, page := httpGet(t, f.oauth.Approve(t, authorize))
	code := c.wait(t)
	f.admit.Store(true)
	cookie := signInCookie(t, f.base, f.token)
	detail := getDetail(t, f.base, cookie)
	for deadline := time.Now().Add(20 * time.Second); detail.Status != "done"; detail = getDetail(t, f.base, cookie) {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end done; it reads %+v; logs %s", detail, f.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then the address asked for an S256 code, the callback said to go back to the terminal, connect exited 0 saying
	// notes is signed in, and the run's call reached the server with the issued bearer token and got its answer
	if !strings.Contains(authorize, "code_challenge_method=S256") {
		t.Errorf("authorize address = %s, want code_challenge_method=S256", authorize)
	}
	if status != http.StatusOK || !strings.Contains(page, "terminal") {
		t.Errorf("callback = %d %q, want 200 pointing to the terminal", status, page)
	}
	if code != 0 || !strings.Contains(c.stdout.String(), "notes is signed in") {
		t.Errorf("connect = %d, stdout %q, stderr %q; want 0 saying notes is signed in", code, c.stdout.String(),
			c.stderr.String())
	}
	issued, refresh := f.oauth.Issued()
	if len(issued) != 1 || len(refresh) != 1 {
		t.Fatalf("issued %d access and %d refresh tokens, want one of each", len(issued), len(refresh))
	}
	if diff := cmp.Diff([]mcpauthtest.Call{{Authorization: "Bearer " + issued[0]}}, f.oauth.Calls()); diff != "" {
		t.Errorf("calls of search (-want +got):\n%s", diff)
	}
	if answer := readBytes(t, filepath.Join(record, "answer")); !strings.Contains(answer, mcpauthtest.Answer) {
		t.Errorf("the run's answer = %s, want %q in it", answer, mcpauthtest.Answer)
	}
	places := map[string]string{
		"the engine's log":        f.logs.String(),
		"connect's output":        c.stdout.String() + c.stderr.String(),
		"the agent's environment": readBytes(t, filepath.Join(record, "env")),
		"the agent's arguments":   readBytes(t, filepath.Join(record, "args")),
		"the agent's MCP config":  readOptional(t, filepath.Join(record, "mcp_config")),
		"the database":            sqliteText(t, f.home),
		"config.yaml":             readBytes(t, filepath.Join(f.home, "config.yaml")),
	}
	for place, text := range places {
		for _, secret := range []string{issued[0], refresh[0]} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds a token of the sign-in", place)
			}
		}
	}
}

func TestMCPConnect_ARunWhoseAccessRunsOutGetsTheToolsAnswerWithRenewedAccess(t *testing.T) {
	// Given notes signed in to with mcp connect, a server whose access runs out at the next call of search, and a
	// claude that calls notes__search and finishes
	f := connectHome(t)
	fastSignIn(t, time.Minute)
	record := t.TempDir()
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"tool notes__search '{}' '"+record+"/answer'; finish_ok; cat '"+stream+"'")
	c := startConnect(t, f.home)
	httpGet(t, f.oauth.Approve(t, c.authorizeURL(t)))
	if code := c.wait(t); code != 0 {
		t.Fatalf("connect = %d, stderr %q", code, c.stderr.String())
	}
	f.oauth.ExpireAtNextCall()

	// When issue 7 runs as M-1
	f.admit.Store(true)
	cookie := signInCookie(t, f.base, f.token)
	detail := getDetail(t, f.base, cookie)
	for deadline := time.Now().Add(20 * time.Second); detail.Status != "done"; detail = getDetail(t, f.base, cookie) {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end done; it reads %+v; logs %s", detail, f.logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then the agent's call got the tool's answer, the server saw one refresh and then the call with the new token,
	// stored in an owner-only file, and no log line holds a token
	if answer := readBytes(t, filepath.Join(record, "answer")); !strings.Contains(answer, mcpauthtest.Answer) {
		t.Errorf("the run's answer = %s, want %q in it", answer, mcpauthtest.Answer)
	}
	issued, refresh := f.oauth.Issued()
	if f.oauth.Refreshes() != 1 || len(issued) != 2 {
		t.Fatalf("%d refreshes issued %d access tokens, want one refresh and two tokens", f.oauth.Refreshes(),
			len(issued))
	}
	if diff := cmp.Diff([]mcpauthtest.Call{{Authorization: "Bearer " + issued[1]}}, f.oauth.Calls()); diff != "" {
		t.Errorf("calls of search (-want +got):\n%s", diff)
	}
	info, err := os.Stat(accessFile(f.home))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || !strings.Contains(readBytes(t, accessFile(f.home)), issued[1]) {
		t.Errorf("access file mode %v, holds the renewed token %v; want 0600 holding it", info.Mode().Perm(),
			strings.Contains(readBytes(t, accessFile(f.home)), issued[1]))
	}
	for _, secret := range slices.Concat(issued, refresh) {
		if strings.Contains(f.logs.String(), secret) {
			t.Errorf("the engine's log holds a token of the sign-in or its renewal")
		}
	}
}

func readOptional(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestMCPConnect_StoresTheAccessInAnOwnerOnlyFileInAnOwnerOnlyFolder(t *testing.T) {
	// Given a running engine with the MCP server notes
	f := connectHome(t)
	fastSignIn(t, time.Minute)

	// When signing in to notes
	c := startConnect(t, f.home)
	httpGet(t, f.oauth.Approve(t, c.authorizeURL(t)))
	code := c.wait(t)

	// Then the access file is 0600 in a 0700 folder
	if code != 0 {
		t.Fatalf("connect = %d, stderr %q", code, c.stderr.String())
	}
	file, err := os.Stat(accessFile(f.home))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Stat(filepath.Dir(accessFile(f.home)))
	if err != nil {
		t.Fatal(err)
	}
	if file.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Errorf("file %v, folder %v; want 0600 and 0700", file.Mode().Perm(), dir.Mode().Perm())
	}
}

func TestMCPConnect_ExitsNonZeroWithoutTheCodeWhenTheTokenEndpointRefusesIt(t *testing.T) {
	// Given a running engine with the MCP server notes
	f := connectHome(t)
	fastSignIn(t, time.Minute)

	// When the browser comes back to the engine with a wrong code
	c := startConnect(t, f.home)
	back := f.oauth.Approve(t, c.authorizeURL(t))
	u, err := url.Parse(back)
	if err != nil {
		t.Fatal(err)
	}
	right := u.Query().Get("code")
	wrong := right + "-wrong"
	httpGet(t, withQuery(t, back, "code", wrong))
	code := c.wait(t)

	// Then connect exits 1 saying the code was refused, holding neither code, and no access is stored
	output := c.stdout.String() + c.stderr.String()
	if code != 1 || !strings.Contains(c.stderr.String(), "refused the code") {
		t.Errorf("connect = %d, stderr %q; want 1 saying the code was refused", code, c.stderr.String())
	}
	if strings.Contains(output, right) || strings.Contains(output, wrong) {
		t.Errorf("connect's output %q holds the code", output)
	}
	assertNoAccessFile(t, f.home)
}

func TestMCPConnect_ExitsNonZeroAtOnceWhenTheSignInIsDeclinedInTheBrowser(t *testing.T) {
	// Given a running engine with the MCP server notes, and sign-ins that wait a minute
	f := connectHome(t)
	fastSignIn(t, time.Minute)

	// When the browser comes back to the engine with the sign-in's state and access_denied in place of a code
	c := startConnect(t, f.home)
	u, err := url.Parse(f.oauth.Approve(t, c.authorizeURL(t)))
	if err != nil {
		t.Fatal(err)
	}
	u.RawQuery = url.Values{"state": {u.Query().Get("state")}, "error": {"access_denied"}}.Encode()
	httpGet(t, u.String())
	code := c.wait(t)

	// Then connect exits 1 naming the refusal, long before the sign-in runs out, and no access is stored
	if code != 1 || !strings.Contains(c.stderr.String(), "access_denied") {
		t.Errorf("connect = %d, stderr %q; want 1 naming access_denied", code, c.stderr.String())
	}
	assertNoAccessFile(t, f.home)
}

func TestMCPConnect_IgnoresACallbackWithAnotherStateAndRunsOut(t *testing.T) {
	// Given a running engine with the MCP server notes, and sign-ins that run out after a second
	f := connectHome(t)
	fastSignIn(t, time.Second)

	// When the browser comes back to the engine with another state
	c := startConnect(t, f.home)
	status, _ := httpGet(t, withQuery(t, f.oauth.Approve(t, c.authorizeURL(t)), "state", "another-state"))
	code := c.wait(t)

	// Then the callback answers 400, connect exits 1 saying the sign-in ran out, and no access is stored
	if status != http.StatusBadRequest {
		t.Errorf("callback = %d, want 400", status)
	}
	if code != 1 || !strings.Contains(c.stderr.String(), "ran out") {
		t.Errorf("connect = %d, stderr %q; want 1 saying the sign-in ran out", code, c.stderr.String())
	}
	assertNoAccessFile(t, f.home)
}

func TestMCPConnect_RefusesACallbackAfterTheSignInRanOut(t *testing.T) {
	// Given a running engine with the MCP server notes, and a sign-in that ran out after 200ms
	f := connectHome(t)
	fastSignIn(t, 200*time.Millisecond)
	c := startConnect(t, f.home)
	authorize := c.authorizeURL(t)
	if code := c.wait(t); code != 1 {
		t.Fatalf("connect = %d, want 1 once the sign-in ran out", code)
	}

	// When the browser comes back to the engine with the sign-in's state
	status, _ := httpGet(t, f.oauth.Approve(t, authorize))

	// Then the callback answers 400 and no access is stored
	if status != http.StatusBadRequest {
		t.Errorf("callback = %d, want 400", status)
	}
	assertNoAccessFile(t, f.home)
}

func TestMCPConnect_RefusesACallbackUsedBefore(t *testing.T) {
	// Given a sign-in to notes that finished
	f := connectHome(t)
	fastSignIn(t, time.Minute)
	c := startConnect(t, f.home)
	back := f.oauth.Approve(t, c.authorizeURL(t))
	httpGet(t, back)
	if code := c.wait(t); code != 0 {
		t.Fatalf("connect = %d, stderr %q", code, c.stderr.String())
	}
	stored := readBytes(t, accessFile(f.home))

	// When the browser comes back to the engine with the same state again
	status, _ := httpGet(t, back)

	// Then the callback answers 400 and the stored access is unchanged
	if status != http.StatusBadRequest {
		t.Errorf("second callback = %d, want 400", status)
	}
	if readBytes(t, accessFile(f.home)) != stored {
		t.Error("the stored access changed")
	}
}

func TestMCPConnect_RefusesAServerTheConfigLacks(t *testing.T) {
	// Given a home without MCP servers
	home, _ := mcpHome(t, mcpHomeConfig)

	// When connecting to notes
	code, _, stderr := runCommand("mcp", "connect", "notes", "--home", home)

	// Then it exits 1 saying notes is not in mcp_servers
	if code != 1 || !strings.Contains(stderr, "notes is not in mcp_servers") {
		t.Errorf("connect = %d, stderr %q; want 1 saying notes is not in mcp_servers", code, stderr)
	}
}

func TestMCPConnect_RefusesAServerReachedByAProgram(t *testing.T) {
	// Given a home whose MCP server notes is a program
	home, _ := mcpHome(t, mcpHomeConfig+"mcp_servers:\n  notes:\n    command: [notes-mcp]\n")

	// When connecting to notes
	code, _, stderr := runCommand("mcp", "connect", "notes", "--home", home)

	// Then it exits 1 saying notes is reached by a program
	if code != 1 || !strings.Contains(stderr, "notes is reached by a program") {
		t.Errorf("connect = %d, stderr %q; want 1 saying notes is reached by a program", code, stderr)
	}
}

func TestMCPConnect_RefusesAServerWhoseURLHasAHashPartWithoutASignIn(t *testing.T) {
	// Given a home whose MCP server notes has a url with a # part, at a server counting its requests
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(ts.Close)
	home, _ := mcpHome(t, mcpHomeConfig+"mcp_servers:\n  notes:\n    url: "+ts.URL+"/mcp#y\n")

	// When connecting to notes
	code, stdout, stderr := runCommand("mcp", "connect", "notes", "--home", home)

	// Then it exits 1 saying the url has a # part, prints no sign-in address, sends no request and stores no access
	if code != 1 || !strings.Contains(stderr, "url has a # part") {
		t.Errorf("connect = %d, stderr %q; want 1 saying the url has a # part", code, stderr)
	}
	if strings.Contains(stdout, "/authorize?") {
		t.Errorf("stdout %q holds a sign-in address", stdout)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("server got %d requests, want none", n)
	}
	assertNoAccessFile(t, home)
}

func holdServerLock(t *testing.T, home string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(home, ".server.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
}

// cancelOnWrite cancels its context at the first write, so waitForCode stops once its database step is done.
type cancelOnWrite struct {
	syncBuffer
	cancel context.CancelFunc
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return w.syncBuffer.Write(p)
}

func waitForCodeUntilItPrints(t *testing.T, home string) (stdout string, err error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &cancelOnWrite{cancel: cancel}
	_, err = waitForCode(ctx, home, "notes", "state", "https://auth.example.com/authorize", out)
	return out.String(), err
}

func TestWaitForCode_RefusesToMigrateWhileAServerHoldsTheHome(t *testing.T) {
	// Given a home whose database lacks the latest migration, and another process holding its server lock
	home := t.TempDir()
	database := filepath.Join(home, "schematicx.db")
	sqlitetest.WriteOneMigrationBehind(t, database)
	before := sqlitetest.LatestMigration(t, database)
	holdServerLock(t, home)

	// When connect's database step runs
	stdout, err := waitForCodeUntilItPrints(t, home)

	// Then it fails naming the home and the running schematicx, prints no address, and leaves the database as it was
	if err == nil || !strings.Contains(err.Error(), "a running schematicx holds home "+home) {
		t.Errorf("error = %v, want one saying a running schematicx holds home %s", err, home)
	}
	if strings.Contains(stdout, "auth.example.com") {
		t.Errorf("stdout %q holds the address", stdout)
	}
	if got := sqlitetest.LatestMigration(t, database); got != before {
		t.Errorf("latest migration = %d, want unchanged %d", got, before)
	}
}

func TestWaitForCode_WorksOnAFullyMigratedDatabaseWhileAServerHoldsTheHome(t *testing.T) {
	// Given a home whose database is fully migrated, and another process holding its server lock
	home := t.TempDir()
	if err := os.Rename(sqlitetest.Path(t), filepath.Join(home, "schematicx.db")); err != nil {
		t.Fatal(err)
	}
	holdServerLock(t, home)

	// When connect's database step runs
	stdout, _ := waitForCodeUntilItPrints(t, home)

	// Then it stores the sign-in and prints the address to open
	if !strings.Contains(stdout, "https://auth.example.com/authorize") {
		t.Errorf("stdout %q does not hold the address", stdout)
	}
}

func TestWaitForCode_MigratesADatabaseThatIsBehindWhenNoServerHoldsTheHome(t *testing.T) {
	// Given a home whose database lacks the latest migration, and no server
	home := t.TempDir()
	database := filepath.Join(home, "schematicx.db")
	sqlitetest.WriteOneMigrationBehind(t, database)

	// When connect's database step runs
	stdout, _ := waitForCodeUntilItPrints(t, home)

	// Then it prints the address and the database has every migration
	if !strings.Contains(stdout, "https://auth.example.com/authorize") {
		t.Errorf("stdout %q does not hold the address", stdout)
	}
	numbers := migrationFileNumbers(t)
	if got, want := sqlitetest.LatestMigration(t, database), numbers[len(numbers)-1]; got != want {
		t.Errorf("latest migration = %d, want %d", got, want)
	}
}
