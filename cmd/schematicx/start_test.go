package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	agentrun "github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/httpapi"
)

type startResult struct {
	code           int
	stdout, stderr string
}

// startOnFreePort runs start's server for home on a listener at 127.0.0.1:0 and returns its base URL, a function that
// cancels it and waits for it to return, and that result.
func startOnFreePort(t *testing.T, home string) (string, func() startResult) {
	t.Helper()
	noIssues := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"factory-bot"}}}`)
			return
		}
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(noIssues.Close)
	return startWithOptions(t, startOptions{gitHubGitURL: cloneOrigin, home: home, github: gateway.Tokens{GitHubURL: noIssues.URL, Main: staticToken("t")}})
}

type staticToken string

// serveTokensLoginAndLabelEvents answers viewer and an issue's label events as factory-bot, reporting if r was either.
func serveTokensLoginAndLabelEvents(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/graphql":
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"factory-bot"}}}`)
	case strings.HasSuffix(r.URL.Path, "/events"):
		_, _ = io.WriteString(w, `[`+
			`{"event":"labeled","label":{"name":"factory:minimal"},"actor":{"login":"factory-bot"},"created_at":"2026-12-01T10:00:00Z"},`+
			`{"event":"labeled","label":{"name":"ready"},"actor":{"login":"factory-bot"},"created_at":"2026-12-01T10:00:00Z"}]`)
	default:
		return false
	}
	return true
}

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }

// startWithOptions is startOnFreePort with every start option given.
func startWithOptions(t *testing.T, opts startOptions) (string, func() startResult) {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return startOnListener(t, opts, listener)
}

// startOnListener is startWithOptions serving on listener, which it closes once the server returned.
func startOnListener(t *testing.T, opts startOptions, listener net.Listener) (string, func() startResult) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serveHome(ctx, opts, func(string) (net.Listener, error) { return listener, nil },
			&out, &errOut, logger)
	}()
	stop := sync.OnceValue(func() startResult {
		cancel()
		code := <-done
		_ = listener.Close()
		return startResult{code: code, stdout: out.String(), stderr: errOut.String()}
	})
	t.Cleanup(func() { stop() })
	return "http://" + listener.Addr().String(), stop
}

func httpGet(t *testing.T, url string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp.StatusCode, string(body)
}

var indexAsset = regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)

func TestStart_ServesTheClientFromAFreshInitHome(t *testing.T) {
	// Given a home that init has just set up
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")

	// When starting and getting / and an asset the index references
	base, _ := startOnFreePort(t, home)
	indexCode, index := httpGet(t, base+"/")
	asset := indexAsset.FindStringSubmatch(index)

	// Then both answer 200 and the index is the client's index.html
	if indexCode != http.StatusOK || !strings.Contains(index, "<title>Schematicx</title>") {
		t.Fatalf("GET / = %d %q, want 200 with the client's index.html", indexCode, index)
	}
	if asset == nil {
		t.Fatalf("index %q references no asset", index)
	}
	if code, _ := httpGet(t, base+asset[1]); code != http.StatusOK {
		t.Errorf("GET %s = %d, want 200", asset[1], code)
	}
}

func TestStart_PrintsOnlyTheAddressAndNeverTheToken(t *testing.T) {
	// Given a home that init has just set up, printing the access token
	home := t.TempDir()
	initOut := mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	token := tokenLine.FindString(initOut)
	if token == "" {
		t.Fatalf("init stdout %q holds no token line", initOut)
	}

	// When starting, serving one request and stopping
	base, stop := startOnFreePort(t, home)
	httpGet(t, base+"/")
	result := stop()

	// Then it exits 0, stdout is exactly the address line, and neither stream holds the token
	if result.code != 0 {
		t.Errorf("start = %d, stderr %q; want 0", result.code, result.stderr)
	}
	if want := base + "/\n"; result.stdout != want {
		t.Errorf("stdout = %q, want %q", result.stdout, want)
	}
	if strings.Contains(result.stdout, token) || strings.Contains(result.stderr, token) {
		t.Errorf("start printed the access token")
	}
}

func TestStart_AnswersTheAPIWith401(t *testing.T) {
	// Given a started server on a fresh init home
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	base, _ := startOnFreePort(t, home)

	// When getting the session
	code, _ := httpGet(t, base+"/api/session")

	// Then it answers 401
	if code != http.StatusUnauthorized {
		t.Errorf("GET /api/session = %d, want 401", code)
	}
}

func TestStart_FailsNamingInitWhenTheHomeHasNoConfig(t *testing.T) {
	// Given a home with no config.yaml
	home := t.TempDir()

	// When running start
	code, stdout, stderr := runCommand("start", "--home", home)

	// Then it exits 1 naming schematicx init, without serving or creating the database
	if code != 1 {
		t.Errorf("start = %d, want 1", code)
	}
	if !strings.Contains(stderr, "schematicx init") {
		t.Errorf("stderr %q does not name schematicx init", stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want no address", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, "schematicx.db")); err == nil {
		t.Errorf("start created the database in a home without config")
	}
}

// rewriteConfig loads the home's config.yaml, applies change and writes it back.
func rewriteConfig(t *testing.T, home string, change func(*config.Config)) {
	t.Helper()
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	change(&cfg)
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestStart_RefusesAZeroSessionIdleDaysWithoutListening(t *testing.T) {
	// Given a home whose config has session_idle_days 0
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	rewriteConfig(t, home, func(c *config.Config) { c.SessionIdleDays = 0 })
	listened := false
	listen := func(string) (net.Listener, error) {
		listened = true
		return nil, net.ErrClosed
	}

	// When serving the home
	var out, errOut bytes.Buffer
	code := serveHome(t.Context(), startOptions{home: home}, listen, &out, &errOut, slog.New(slog.DiscardHandler))

	// Then it returns 2 naming session_idle_days, prints no address, and never listens
	if code != 2 {
		t.Errorf("serveHome = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "session_idle_days") {
		t.Errorf("stderr %q does not name session_idle_days", errOut.String())
	}
	if out.String() != "" {
		t.Errorf("stdout = %q, want no address", out.String())
	}
	if listened {
		t.Error("serveHome listened despite session_idle_days 0")
	}
}

// writeListen rewrites home's config to the given listen address and no session_idle_days.
func writeListen(t *testing.T, home, listen string) {
	t.Helper()
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("definition: "+cfg.Definition+"\nlisten: "+listen+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStart_WarnsOnStderrForANonLoopbackListenAddress(t *testing.T) {
	// Given a home whose config listens on 0.0.0.0:0 without session_idle_days
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	writeListen(t, home, "0.0.0.0:0")

	// When starting, serving one request and stopping
	base, stop := startOnFreePort(t, home)
	httpGet(t, base+"/")
	result := stop()

	// Then stderr warns naming the address and the 7-day session, and stdout is exactly the address line
	if !strings.Contains(result.stderr, "0.0.0.0:0") || !strings.Contains(result.stderr, "7 days") {
		t.Errorf("stderr = %q, want a warning naming 0.0.0.0:0 and 7 days", result.stderr)
	}
	if want := base + "/\n"; result.stdout != want {
		t.Errorf("stdout = %q, want %q", result.stdout, want)
	}
}

func TestStart_DoesNotWarnForALoopbackListenAddressOnANonDefaultPort(t *testing.T) {
	// Given a home whose config listens on 127.0.0.1:4620
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	writeListen(t, home, "127.0.0.1:4620")

	// When starting, serving one request and stopping
	base, stop := startOnFreePort(t, home)
	httpGet(t, base+"/")
	result := stop()

	// Then it exits 0 with nothing on stderr
	if result.code != 0 {
		t.Errorf("start = %d, want 0", result.code)
	}
	if result.stderr != "" {
		t.Errorf("stderr = %q, want empty", result.stderr)
	}
}

func TestIsLoopbackListen_HoldsOnlyForLoopbackHosts(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:4620", true},
		{"127.1.2.3:80", true},
		{"[::1]:4620", true},
		{"localhost:4620", true},
		{"LOCALHOST:4620", true},
		{"0.0.0.0:4620", false},
		{"[::]:4620", false},
		{"192.168.1.5:4620", false},
		{"example.com:4620", false},
		{":4620", false},
		{"127.0.0.1", false},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			// Given a listen address
			// When checking whether only this machine may reach it
			got := isLoopbackListen(tt.addr)

			// Then it holds exactly for loopback hosts
			if got != tt.want {
				t.Errorf("isLoopbackListen(%q) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestBrowserURL_UsesLocalhostOnlyForAWildcardHost(t *testing.T) {
	tests := []struct {
		name string
		addr *net.TCPAddr
		want string
	}{
		{"ipv4 wildcard", &net.TCPAddr{IP: net.IPv4zero, Port: 4620}, "http://localhost:4620/"},
		{"ipv6 wildcard", &net.TCPAddr{IP: net.IPv6unspecified, Port: 4620}, "http://localhost:4620/"},
		{"no host", &net.TCPAddr{Port: 4620}, "http://localhost:4620/"},
		{"loopback", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 4620}, "http://127.0.0.1:4620/"},
		{"lan host", &net.TCPAddr{IP: net.ParseIP("192.168.1.5"), Port: 4620}, "http://192.168.1.5:4620/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a listener address
			// When turning it into the URL to print
			got := browserURL(tt.addr)

			// Then a wildcard host becomes localhost and a specific host is kept
			if got != tt.want {
				t.Errorf("browserURL(%v) = %q, want %q", tt.addr, got, tt.want)
			}
		})
	}
}

func TestStart_RefusesADefinitionThatDoesNotReadWithoutListening(t *testing.T) {
	// Given a home whose definition's factory has lost its letter
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	factoryFile := filepath.Join(cfg.Definition, "factories", "minimal", "factory.yaml")
	if err := os.WriteFile(factoryFile, []byte("name: Minimal\ncolor: blue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listened := false
	listen := func(string) (net.Listener, error) {
		listened = true
		return nil, net.ErrClosed
	}

	// When serving the home
	var out, errOut bytes.Buffer
	code := serveHome(t.Context(), startOptions{home: home}, listen, &out, &errOut,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then it returns 2, names the factory file and the missing letter, and never listens
	if code != 2 {
		t.Errorf("serveHome = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), factoryFile) || !strings.Contains(errOut.String(), "letter") {
		t.Errorf("stderr = %q, want the problem naming %s and letter", errOut.String(), factoryFile)
	}
	if listened {
		t.Error("serveHome listened despite the bad definition")
	}
}

func TestStart_RefusesAScheduleOnARepoItDoesNotServe(t *testing.T) {
	// Given a home serving acme/widgets whose definition schedules a start on acme/other
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	stationFile := filepath.Join(cfg.Definition, "factories", "minimal", "stations", "answer.md")
	station := "---\nstarts_on: { schedule: \"@daily\", repos: [acme/other] }\nnext: end\n---\nA.\n"
	if err := os.WriteFile(stationFile, []byte(station), 0o600); err != nil {
		t.Fatal(err)
	}
	listened := false
	listen := func(string) (net.Listener, error) {
		listened = true
		return nil, net.ErrClosed
	}

	// When serving the home
	var out, errOut bytes.Buffer
	code := serveHome(t.Context(), startOptions{home: home}, listen, &out, &errOut,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then it returns 2 naming the station file and the repo, and never listens
	if code != 2 || !strings.Contains(errOut.String(), stationFile) || !strings.Contains(errOut.String(), "acme/other") {
		t.Errorf("serveHome = %d, stderr %q; want 2 naming %s and acme/other", code, errOut.String(), stationFile)
	}
	if listened {
		t.Error("serveHome listened despite the unserved repo")
	}
}

func serveHomeWithJiraStatuses(t *testing.T, statuses string) (code int, stderr string, listened bool) {
	t.Helper()
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	f, err := os.OpenFile(filepath.Join(home, "config.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("jira:\n  site: https://acme.atlassian.net\n  projects:\n" +
		"    - { key: ABC, repo: acme/widgets, statuses: " + statuses + " }\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	listen := func(string) (net.Listener, error) {
		listened = true
		return nil, net.ErrClosed
	}
	var out, errOut bytes.Buffer
	code = serveHome(t.Context(), startOptions{home: home}, listen, &out, &errOut,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return code, errOut.String(), listened
}

func TestStart_RefusesAJiraStatusForAStationNoFactoryHasWithoutListening(t *testing.T) {
	// Given a home whose jira project ABC names reviw, a station the minimal factory does not have

	// When serving the home
	code, stderr, listened := serveHomeWithJiraStatuses(t, "{ answer: In Progress, reviw: In Review }")

	// Then it returns 2 naming the project and reviw, and never listens
	if code != 2 || !strings.Contains(stderr, "project ABC") || !strings.Contains(stderr, "reviw") {
		t.Errorf("serveHome = %d, stderr %q; want 2 naming ABC and reviw", code, stderr)
	}
	if listened {
		t.Error("serveHome listened despite the unknown station")
	}
}

func TestStart_TakesJiraStatusesForTheFactorysStationsAndEnd(t *testing.T) {
	// Given a home whose jira project ABC names answer, the minimal factory's station, and end

	// When serving the home
	_, stderr, listened := serveHomeWithJiraStatuses(t, "{ answer: In Progress, end: Done }")

	// Then it goes on to listen
	if !listened {
		t.Errorf("serveHome did not listen; stderr %q", stderr)
	}
}

func TestWorkItemsSettings_TakesTheReposAndTheFirstLabelOfTheFirstFactoryByKey(t *testing.T) {
	// Given two repos and two factories out of key order, the first by key labelling only its second station
	cfg := config.Config{Repos: []config.Repo{{GitHub: "acme/widgets"}, {GitHub: "acme/gadgets"}}}
	def := factory.Definition{Factories: []factory.Factory{
		{Key: "zeta", Letter: "Z", Stations: []factory.Station{{StartsOn: factory.StartsOn{Label: "zeta-label"}}}},
		{Key: "alpha", Letter: "A", Stations: []factory.Station{
			{StartsOn: factory.StartsOn{Manual: true}},
			{StartsOn: factory.StartsOn{Label: "ready"}},
		}},
	}}

	// When building the work items settings
	got := workItemsSettings(cfg, definition.Fixed(def))
	factoryLabel, trigger := got.TriggerLabels()

	// Then they hold the repos, alpha's label and alpha's factory label
	if diff := cmp.Diff([]string{"acme/widgets", "acme/gadgets"}, got.Repos); diff != "" {
		t.Errorf("repos (-want +got):\n%s", diff)
	}
	if trigger != "ready" {
		t.Errorf("trigger label = %q, want ready", trigger)
	}
	if factoryLabel != "factory:alpha" {
		t.Errorf("factory label = %q, want factory:alpha", factoryLabel)
	}
}

func TestWorkItemsSettings_TakesTheDefinitionsFactories(t *testing.T) {
	// Given a definition of gizmo and zeta
	def := factory.Definition{Factories: []factory.Factory{{Key: "gizmo", Letter: "G"}, {Key: "zeta", Letter: "Z"}}}

	// When building the work items settings
	got := workItemsSettings(config.Config{}, definition.Fixed(def))

	// Then they hold both factories
	if diff := cmp.Diff(def.Factories, got.Definition.Current().Factories); diff != "" {
		t.Errorf("factories (-want +got):\n%s", diff)
	}
}

func TestWorkItemsSettings_TakesTheLabelOfALaterFactoryWhenTheFirstHasNone(t *testing.T) {
	// Given alpha starting only by hand and beta starting on the label ready
	def := factory.Definition{Factories: []factory.Factory{
		{Key: "beta", Letter: "B", Stations: []factory.Station{{StartsOn: factory.StartsOn{Label: "ready"}}}},
		{Key: "alpha", Letter: "A", Stations: []factory.Station{{StartsOn: factory.StartsOn{Manual: true}}}},
	}}

	// When building the work items settings
	got := workItemsSettings(config.Config{}, definition.Fixed(def))
	factoryLabel, trigger := got.TriggerLabels()

	// Then the trigger label and the factory label are beta's
	if trigger != "ready" {
		t.Errorf("trigger label = %q, want ready", trigger)
	}
	if factoryLabel != "factory:beta" {
		t.Errorf("factory label = %q, want factory:beta", factoryLabel)
	}
}

func TestStart_AdmitsALabelledIssueFromGitHubIntoTheWorkItems(t *testing.T) {
	// Given a fresh init home on acme/widgets and a fake GitHub with issue 7 labelled factory:minimal and ready
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes"))
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Path != "/repos/acme/widgets/issues" || r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Add a widget","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	}))
	defer fakeGitHub.Close()

	// When starting with a short poll interval and getting the work items until one shows
	base, _ := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")}, pollInterval: 10 * time.Millisecond,
	})
	cookie := signInCookie(t, base, token)
	var body string
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(body, "Add a widget") && time.Now().Before(deadline) {
		body = getWithCookie(t, base+"/api/work-items", cookie)
	}

	// Then the work items hold issue 7 as M-1
	if !strings.Contains(body, `"id":"M-1"`) || !strings.Contains(body, `"title":"Add a widget"`) {
		t.Errorf("GET /api/work-items = %s, want issue 7 as M-1", body)
	}
}

func TestStart_WarnsOnceWhenTheTokensLoginCannotBeLearned(t *testing.T) {
	// Given a fresh init home on acme/widgets and a fake GitHub answering /graphql with a GraphQL error
	home := t.TempDir()
	mustInit(t, "--home", home, "--repo", t.TempDir(), "--github", "acme/widgets", "--yes")
	listed := make(chan struct{}, 16)
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/graphql":
			_, _ = io.WriteString(w, `{"errors":[{"message":"Resource not accessible by integration"}]}`)
			return
		case "/repos/acme/widgets/issues":
			select {
			case listed <- struct{}{}:
			default:
			}
		}
		_, _ = io.WriteString(w, "[]")
	}))
	defer fakeGitHub.Close()

	// When starting with a short poll interval, waiting for two polls and stopping
	_, stop := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")}, pollInterval: 10 * time.Millisecond,
	})
	for range 2 {
		select {
		case <-listed:
		case <-time.After(10 * time.Second):
			t.Fatal("GitHub's issues were not listed twice")
		}
	}
	result := stop()

	// Then stderr holds the warning exactly once
	if got := strings.Count(result.stderr, unknownLoginWarning); got != 1 {
		t.Errorf("warnings = %d in stderr %q, want 1", got, result.stderr)
	}
}

func signInCookie(t *testing.T, base, token string) *http.Cookie {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/session",
		strings.NewReader(`{"token":"`+token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || len(resp.Cookies()) == 0 {
		t.Fatalf("sign in = %d with %d cookies, want 204 with a cookie", resp.StatusCode, len(resp.Cookies()))
	}
	return resp.Cookies()[0]
}

func getWithCookie(t *testing.T, url string, cookie *http.Cookie) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestStart_ShutsDownWithinTheTimeoutWhileAnEventStreamIsOpen(t *testing.T) {
	// Given a started server whose work item M-1 has a run held by a claude that sleeps, and M-1's event stream open
	clone, origin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"-C", origin, "init", "--quiet", "--bare", "--initial-branch=main"},
		{"-C", clone, "init", "--quiet", "--initial-branch=main"},
		{"-C", clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"-C", clone, "remote", "add", "origin", origin},
		{"-C", clone, "push", "--quiet", "origin", "main"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Add a widget","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	}))
	defer fakeGitHub.Close()
	base, stop := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")}, pollInterval: 10 * time.Millisecond,
	})
	cookie := signInCookie(t, base, token)
	deadline := time.Now().Add(10 * time.Second)
	for body := ""; !strings.Contains(body, `"id":"M-1"`); body = getWithCookie(t, base+"/api/work-items", cookie) {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 was not admitted; work items %s", body)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/work-items/M-1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	stream := bufio.NewReader(resp.Body)
	if line, err := stream.ReadString('\n'); err != nil || !strings.Contains(line, `"kind":"issue"`) {
		t.Fatalf("first line of the stream = %q, %v; want the issue entry", line, err)
	}

	// When stopping the server
	began := time.Now()
	result := stop()
	took := time.Since(began)

	// Then it exits 0 within the shutdown timeout
	if result.code != 0 || took >= shutdownTimeout {
		t.Errorf("stop = %d after %s, stderr %q; want 0 within %s", result.code, took, result.stderr, shutdownTimeout)
	}
}

// fakeClaudeOnPath puts a claude first on PATH that runs script.
func fakeClaudeOnPath(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type detailWire struct {
	Status string `json:"status"`
	Run    struct {
		FailureReason string `json:"failureReason"`
		Entries       []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"entries"`
	} `json:"run"`
}

func getDetail(t *testing.T, base string, cookie *http.Cookie) detailWire {
	t.Helper()
	body := getWithCookie(t, base+"/api/work-items/M-1", cookie)
	var d detailWire
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatalf("GET /api/work-items/M-1 = %s: %v", body, err)
	}
	return d
}

// runHome is an initialised home serving the git clone of acme/widgets, whose fake GitHub admits issue 7 as M-1.
func runHome(t *testing.T) (home, clone, token string, opts startOptions) {
	t.Helper()
	clone = gitClone(t)
	home = t.TempDir()
	token = tokenLine.FindString(mustInit(t, "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"))
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Query().Get("labels") != "factory:minimal" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		_, _ = io.WriteString(w, `[{"number":7,"title":"Add a widget","body":"Please","created_at":"2026-12-01T10:00:00Z",`+
			`"user":{"login":"octo"},"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
	}))
	t.Cleanup(fakeGitHub.Close)
	return home, clone, token, startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")}, pollInterval: 10 * time.Millisecond,
	}
}

// gitClone is a git repository with one empty commit on main, which its bare origin in t.TempDir() also has.
func gitClone(t *testing.T) string {
	t.Helper()
	clone, origin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"-C", origin, "init", "--quiet", "--bare", "--initial-branch=main"},
		{"-C", clone, "init", "--quiet", "--initial-branch=main"},
		{"-C", clone, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", "init"},
		{"-C", clone, "remote", "add", "origin", origin},
		{"-C", clone, "push", "--quiet", "origin", "main"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return clone
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for _, err := os.Stat(path); err != nil; _, err = os.Stat(path) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not appear", filepath.Base(path))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStart_RefusesASecondServerOnTheSameHomeAndLeavesTheLiveRunAlone(t *testing.T) {
	// Given a server on a home whose work item M-1 has a run held by a hanging claude
	started := filepath.Join(t.TempDir(), "started")
	fakeClaudeOnPath(t, "[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'; exec sleep 60")
	home, _, token, opts := runHome(t)
	base, _ := startWithOptions(t, opts)
	waitForFile(t, started)

	// When a second server starts on the same home
	var out, errOut bytes.Buffer
	// A second server that wrongly serves returns at this deadline instead of hanging the test.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	code := serveHome(ctx, opts, func(string) (net.Listener, error) {
		var lc net.ListenConfig
		return lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	}, &out, &errOut, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Then it returns 1 naming the busy home, and M-1's run is still running in its worktree
	if code != 1 || !strings.Contains(errOut.String(), "already served") {
		t.Errorf("second serveHome = %d, stderr %q; want 1 naming the busy home", code, errOut.String())
	}
	if d := getDetail(t, base, signInCookie(t, base, token)); d.Status != "running" {
		t.Errorf("M-1 after the second start = %+v, want running", d)
	}
	if _, err := os.Stat(filepath.Join(home, "checkouts", "M-1")); err != nil {
		t.Errorf("M-1's worktree after the second start: %v", err)
	}
}

func TestStart_FailsARunLeftRunningByARestartAndLetsItBeRetried(t *testing.T) {
	// Given a home whose work item M-1 has a run held by a hanging claude when the server stops
	dir := t.TempDir()
	started, calls := filepath.Join(dir, "started"), filepath.Join(dir, "calls")
	fakeClaudeOnPath(t, "[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'; exec sleep 60")
	home, clone, token, opts := runHome(t)
	_, stop := startWithOptions(t, opts)
	waitForFile(t, started)
	if result := stop(); result.code != 0 {
		t.Fatalf("first stop = %d, stderr %q", result.code, result.stderr)
	}
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"echo call >> '"+calls+"'; finish_ok; cat '"+stream+"'")

	// When starting again, reading M-1, retrying it and reading it until its new run ends
	base, _ := startWithOptions(t, opts)
	cookie := signInCookie(t, base, token)
	recovered := getDetail(t, base, cookie)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/work-items/M-1/retry", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	retried := getDetail(t, base, cookie)
	for deadline := time.Now().Add(10 * time.Second); retried.Status != "done"; retried = getDetail(t, base, cookie) {
		if time.Now().After(deadline) {
			t.Fatalf("M-1 did not end done after the retry; it reads %+v", retried)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Then M-1 read failed by the restart with a failed entry, its worktree was gone, the retry was accepted and
	// claude ran only for the retry
	last := recovered.Run.Entries[len(recovered.Run.Entries)-1]
	if recovered.Status != "failed" || recovered.Run.FailureReason != "stopped by a restart" ||
		last.Kind != "failed" || last.Text != "stopped by a restart" {
		t.Errorf("M-1 after the restart = %+v, want failed by the restart with a failed entry", recovered)
	}
	worktree := filepath.Join(home, "checkouts", "M-1")
	if out, err := exec.CommandContext(t.Context(), "git", "-C", clone, "worktree", "list").CombinedOutput(); err != nil ||
		strings.Contains(string(out), worktree) {
		t.Errorf("worktree list = %q, %v; want no %s", out, err, worktree)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("POST retry = %d, want 204", resp.StatusCode)
	}
	if data, err := os.ReadFile(calls); err != nil || strings.Count(string(data), "call") != 1 {
		t.Errorf("claude calls after the restart = %q, %v; want one", data, err)
	}
}

func TestStart_FailsARunOfItsOwnRunnerWhoseTurnAKilledStartLeftLiveAtOnce(t *testing.T) {
	// Given a home whose work item M-1 has a run held by a hanging claude, and its turn's job left live by a start
	// that was killed instead of stopped
	started := filepath.Join(t.TempDir(), "started")
	fakeClaudeOnPath(t, "[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'; exec sleep 60")
	home, _, token, opts := runHome(t)
	_, stop := startWithOptions(t, opts)
	waitForFile(t, started)
	if result := stop(); result.code != 0 {
		t.Fatalf("first stop = %d, stderr %q", result.code, result.stderr)
	}
	reopenTurnJobs(t, filepath.Join(home, "schematicx.db"))

	// When starting again and reading M-1
	base, _ := startWithOptions(t, opts)
	recovered := getDetail(t, base, signInCookie(t, base, token))

	// Then M-1 reads failed by the restart, without waiting for its runner to come back
	if recovered.Status != "failed" || recovered.Run.FailureReason != agentrun.RestartReason {
		t.Errorf("M-1 after the restart = %+v, want failed with %q", recovered, agentrun.RestartReason)
	}
}

func TestStart_EndsTheTurnOfItsOwnRunnerWithinTheShutdownTimeoutWhenStopped(t *testing.T) {
	// Given a started server whose work item M-1 has a run held by a hanging claude of its own runner
	started := filepath.Join(t.TempDir(), "started")
	fakeClaudeOnPath(t, "[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'; exec sleep 60")
	home, _, _, opts := runHome(t)
	_, stop := startWithOptions(t, opts)
	waitForFile(t, started)

	// When stopping the server
	began := time.Now()
	result := stop()
	took := time.Since(began)

	// Then it exits 0 within the shutdown timeout with the turn's job ended, as its runner's end got past the gate
	if result.code != 0 || took >= shutdownTimeout {
		t.Fatalf("stop = %d after %s, stderr %q; want 0 within %s", result.code, took, result.stderr, shutdownTimeout)
	}
	if live := liveTurnJobs(t, filepath.Join(home, "schematicx.db")); live != 0 {
		t.Errorf("%d turn jobs live after the stop, want 0", live)
	}
}

func TestStart_LetsACallThroughTheGatewayUnderWayWhenStoppedFinishWithItsRealAnswer(t *testing.T) {
	// Given a started server whose definition is a clone of acme/factory, and a fake GitHub that holds its list of open
	// pull requests, which has the open edit #3 of minimal, until the test lets it go
	asked, release := make(chan struct{}), make(chan struct{})
	var askedOnce sync.Once
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveTokensLoginAndLabelEvents(w, r) {
			return
		}
		if r.URL.Path != "/repos/acme/factory/pulls" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		askedOnce.Do(func() { close(asked) })
		<-release
		_, _ = io.WriteString(w, `[{"number":3,"html_url":"https://github.com/acme/factory/pull/3",`+
			`"head":{"ref":"factory-edit/minimal-1"}}]`)
	}))
	t.Cleanup(fakeGitHub.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", gitClone(t), "--github", "acme/widgets", "--yes"))
	var dir string
	rewriteConfig(t, home, func(c *config.Config) { dir = c.Definition })
	for _, args := range [][]string{
		{"init", "--quiet", dir},
		{"-C", dir, "remote", "add", "origin", "https://github.com/acme/factory.git"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	base, stop := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin, home: home, pollInterval: time.Hour,
		github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")},
	})
	cookie := signInCookie(t, base, token)
	edit := `{"changes":[{"path":"factories/minimal/stations/triage.md","content":"Triage it.\n"}]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/factories/minimal/edits",
		strings.NewReader(edit))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	answered := make(chan string, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			answered <- err.Error()
			return
		}
		_ = resp.Body.Close()
		answered <- resp.Status
	}()
	<-asked

	// When the server is stopped while GitHub holds the list, and GitHub answers once the server takes no new call
	stopped := make(chan startResult, 1)
	go func() { stopped <- stop() }()
	for deadline := time.Now().Add(shutdownTimeout); ; time.Sleep(10 * time.Millisecond) {
		if code, _ := httpGet(t, base+"/api/session"); code == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server never refused a new call after the stop")
		}
	}
	close(release)

	// Then the save gets GitHub's answer, refused for the open #3, and the server exits 0
	if got := <-answered; got != "409 Conflict" {
		t.Errorf("POST edits = %s, want 409 Conflict for the open edit #3", got)
	}
	if result := <-stopped; result.code != 0 {
		t.Errorf("stop = %d, stderr %q; want 0", result.code, result.stderr)
	}
}

// liveTurnJobs counts the turn jobs in the database at path that have not ended.
func liveTurnJobs(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE kind = 'turn' AND ended = 0").Scan(&n); err != nil {
		t.Fatalf("count live turn jobs: %v", err)
	}
	return n
}

// reopenTurnJobs marks the turn jobs in the database at path not ended, as a process killed before it ended them
// leaves them.
func reopenTurnJobs(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	res, err := db.ExecContext(t.Context(), "UPDATE jobs SET ended = 0 WHERE kind = 'turn'")
	if err != nil {
		t.Fatalf("reopen turn jobs: %v", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		t.Fatalf("reopen turn jobs: %d rows, %v; want some", n, err)
	}
}

func TestStart_TrustsTheTokensNewLoginAfterARunsListIssuesAnswers401(t *testing.T) {
	// Given a home on acme/widgets whose fake GitHub lists issues 7 and 8, with 7's labels added by old-bot and 8's by
	// new-bot, answers viewer old-bot first and new-bot after, and refuses list_issues' read with 401; and a claude that
	// calls list_issues and finishes
	stream, err := filepath.Abs(filepath.Join("..", "..", "internal", "engine", "testdata", "success.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	fakeClaudeOnPath(t, fakeclaude.Header(t)+"tool list_issues '{}'; finish_ok; cat '"+stream+"'")
	home := t.TempDir()
	token := tokenLine.FindString(mustInit(t, "--home", home, "--repo", gitClone(t), "--github", "acme/widgets", "--yes"))
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	station := "---\nstarts_on: { label: ready }\nnext: end\ntools: [list_issues]\n---\nList the issues.\n"
	if err := os.WriteFile(filepath.Join(cfg.Definition, "factories", "minimal", "stations", "answer.md"),
		[]byte(station), 0o600); err != nil {
		t.Fatal(err)
	}
	var loginReads atomic.Int32
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/graphql":
			login := "new-bot"
			if loginReads.Add(1) == 1 {
				login = "old-bot"
			}
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+login+`"}}}`)
		case "/repos/acme/widgets/issues/7/events":
			_, _ = io.WriteString(w, labelEventsBy("old-bot"))
		case "/repos/acme/widgets/issues/8/events":
			_, _ = io.WriteString(w, labelEventsBy("new-bot"))
		case "/repos/acme/widgets/issues":
			if r.URL.Query().Get("labels") != "factory:minimal" {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `[`+
				`{"number":7,"title":"A","created_at":"2026-12-01T10:00:00Z","user":{"login":"octo"},`+
				`"labels":[{"name":"factory:minimal"},{"name":"ready"}]},`+
				`{"number":8,"title":"B","created_at":"2026-12-01T10:00:00Z","user":{"login":"octo"},`+
				`"labels":[{"name":"factory:minimal"},{"name":"ready"}]}]`)
		default:
			_, _ = io.WriteString(w, "[]")
		}
	}))
	defer fakeGitHub.Close()

	// When starting, so that issue 7's run calls list_issues and gets the 401
	base, _ := startWithOptions(t, startOptions{
		gitHubGitURL: cloneOrigin,
		home:         home, github: gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")}, pollInterval: 10 * time.Millisecond,
	})

	// Then issue 8, labelled by the token's new login, is admitted as M-2
	cookie := signInCookie(t, base, token)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if strings.Contains(getWithCookie(t, base+"/api/work-items/M-2", cookie), `"status"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("M-2 was not admitted; /graphql was read %d times", loginReads.Load())
		}
	}
}

// labelEventsBy is an issue's events with factory:minimal and ready both added by login.
func labelEventsBy(login string) string {
	return `[` +
		`{"event":"labeled","label":{"name":"factory:minimal"},"actor":{"login":"` + login + `"},` +
		`"created_at":"2026-12-01T10:00:00Z"},` +
		`{"event":"labeled","label":{"name":"ready"},"actor":{"login":"` + login + `"},` +
		`"created_at":"2026-12-01T10:00:00Z"}]`
}

func TestCheckIdentityLogins_CountsAnIdentityWhoseNewTokenIsAnotherLoginAsChecked(t *testing.T) {
	// Given identity altair, first read as altair-bot, whose new token is vega-bot's, and identity vega as vega-bot
	gw := &gateway.Client{}
	identities := map[string]*gateway.Client{"altair": gw.As("altair"), "vega": gw.As("vega")}
	read := func(_ context.Context, client *gateway.Client) (string, error) {
		if client.Identity() == "altair" {
			return "", &github.AccountChangedError{Identity: "altair", Login: "altair-bot", Other: "vega-bot"}
		}
		return "vega-bot", nil
	}

	// When checking the identities' logins
	checked, err := checkIdentityLogins(t.Context(), "factory-bot", identities, io.Discard,
		slog.New(slog.NewTextHandler(io.Discard, nil)), read)

	// Then every login is known by its first read, with no repeat
	if !checked || err != nil {
		t.Errorf("checkIdentityLogins = %v, %v; want true, nil", checked, err)
	}
}

// noCopies are gateway copies of no repo.
func noCopies(t *testing.T) gateway.CopiesConfig {
	return gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return "" }}
}

// cloneOrigin is the origin of repo's configured clone, the stand-in for GitHub that the tests' gateways reach.
func cloneOrigin(repo config.Repo) string {
	out, err := exec.CommandContext(context.Background(), "git", "-C", repo.Path, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestGitHubGitURL_IsGitHubsAddressOfTheRepoWhateverItsClonesOrigin(t *testing.T) {
	// Given a configured repo whose clone's origin is a mirror
	clone := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", "https://mirror.example.com/acme/widgets.git"}} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", clone}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	repo := config.Repo{GitHub: "acme/widgets", Path: clone}

	// When the gateway's address for the repo is read
	got := gitHubGitURL("")(repo)

	// Then it is GitHub's, and not the mirror's
	if want := "https://github.com/acme/widgets.git"; got != want {
		t.Errorf("address = %q, want %q", got, want)
	}
}

// gatewayReads answers the reads of startGateway's client set by readThroughGateway for a config of the definition
// folder dir serving acme/widgets and acme/gadgets, against a fake GitHub that has PR 12 at abc with a failed check
// and the open edit pull request #3 of the factory full, and a function that stops the gateway.
func gatewayReads(t *testing.T, dir string) (httpapi.WorkItems, func()) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/widgets/pulls/12", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"number":12,"state":"open","head":{"sha":"abc"}}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/check-runs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"check_runs":[{"name":"test","status":"completed","conclusion":"failure"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/widgets/commits/abc/status", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"statuses":[]}`)
	})
	mux.HandleFunc("GET /repos/acme/factory/pulls", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"number":3,"html_url":"https://github.com/acme/factory/pull/3",`+
			`"head":{"ref":"factory-edit/full-1"}}]`)
	})
	fakeGitHub := httptest.NewServer(mux)
	t.Cleanup(fakeGitHub.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw, _, stop, err := startGateway(t.Context(), gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")},
		gateway.Settings{}, noCopies(t), nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	reads, stopPulling := gatewayJobsClient(t.Context(), t, gw)
	stopOnce := sync.OnceFunc(func() {
		stopPulling()
		if err := stop(t.Context()); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stopOnce)
	cfg := config.Config{Definition: dir, Repos: []config.Repo{{GitHub: "acme/widgets"}, {GitHub: "acme/gadgets"}}}
	def, err := definition.NewHolder(dir, servedRepos(cfg), nil, nil, nil, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	workItems := workItemsSettings(cfg, def)
	readThroughGateway(&workItems, cfg, nil, reads)
	return workItems, stopOnce
}

// definitionCloneOfAcmeFactory is a git work tree with origin acme/factory on GitHub holding examples/full in the
// folder it answers.
func definitionCloneOfAcmeFactory(t *testing.T) string {
	t.Helper()
	parent := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(parent))
	for _, args := range [][]string{
		{"init", "--quiet", parent},
		{"-C", parent, "remote", "add", "origin", "https://github.com/acme/factory.git"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	dir := filepath.Join(parent, "definition")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "examples", "full"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStart_ReadsTheOversightsPullRequestAndChecksThroughTheGateway(t *testing.T) {
	// Given the work items' reads set by start, and a fake GitHub with PR 12 of acme/widgets at abc, whose test failed
	workItems, stopGateway := gatewayReads(t, definitionCloneOfAcmeFactory(t))

	// When reading PR 12 and its checks while the gateway serves, and PR 12 again once it is stopped
	pr, prErr := workItems.Pulls.PullRequest(t.Context(), "acme/widgets", 12)
	checks, checksErr := workItems.Pulls.Checks(t.Context(), "acme/widgets", "abc")
	stopGateway()
	_, stoppedErr := workItems.Pulls.PullRequest(t.Context(), "acme/widgets", 12)

	// Then the reads answer GitHub's while the gateway serves, and fail once it is stopped though GitHub still answers
	if prErr != nil || pr.HeadSHA != "abc" {
		t.Errorf("PullRequest = %+v, %v; want PR 12 at abc", pr, prErr)
	}
	if diff := cmp.Diff([]github.Check{{Name: "test", Failed: true}}, checks); checksErr != nil || diff != "" {
		t.Errorf("Checks = %v (-want +got):\n%s", checksErr, diff)
	}
	if stoppedErr == nil {
		t.Error("PullRequest with the gateway stopped = nil, want it to fail")
	}
}

func TestStart_ReadsTheDefinitionEditorsPullRequestsThroughTheGateway(t *testing.T) {
	// Given the definition editor set by start on a clone of acme/factory, whose edit pull request #3 of full is open
	dir := definitionCloneOfAcmeFactory(t)
	workItems, stopGateway := gatewayReads(t, dir)
	const review = "factories/full/stations/review.md"
	live, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(review)))
	if err != nil {
		t.Fatal(err)
	}
	edit := factoryedit.Edit{Changes: []factoryedit.FileChange{{Path: review, Content: string(live) + "\nAlso read the tests.\n"}}}

	// When saving an edit of full by pull request while the gateway serves, and again once it is stopped
	_, _, servedErr := workItems.Editor.SavePullRequest(t.Context(), "full", edit)
	stopGateway()
	_, _, stoppedErr := workItems.Editor.SavePullRequest(t.Context(), "full", edit)

	// Then the save is refused for the open #3 GitHub listed, and fails without that answer once the gateway is stopped
	var open *factoryedit.OpenEditError
	if !errors.As(servedErr, &open) || open.Number != 3 {
		t.Errorf("SavePullRequest = %v, want *factoryedit.OpenEditError for #3", servedErr)
	}
	if stoppedErr == nil || errors.As(stoppedErr, &open) {
		t.Errorf("SavePullRequest with the gateway stopped = %v, want another error", stoppedErr)
	}
}

// gatewayJobsClient is the engine's client of gw, putting its calls on a board that gw takes jobs from, as start wires
// them, until the stop it answers; ctx is the start's.
func gatewayJobsClient(ctx context.Context, t *testing.T, gw *gateway.Server) (*gateway.Client, func()) {
	t.Helper()
	board := gatewayjobs.NewBoard()
	jobs := httptest.NewServer(gatewayjobs.NewHandler(board, "jobs-key", slog.New(slog.DiscardHandler)))
	t.Cleanup(jobs.Close)
	stop := pullGatewayJobs(ctx, gw, board, &gatewayjobs.Taker{
		BaseURL: jobs.URL, Key: "jobs-key", HTTP: jobs.Client(), RetryWait: time.Millisecond,
	}, slog.New(slog.DiscardHandler))
	t.Cleanup(stop)
	return gw.Client(board), stop
}

func TestStartGateway_CarriesAWriteSentAfterTheSignalToItsEnd(t *testing.T) {
	// Given a gateway started under a context the signal has since canceled, in front of a GitHub taking comments
	var posted atomic.Int32
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/5/comments" {
			posted.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":1}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fakeGitHub.Close)
	signalled, signal := context.WithCancel(t.Context())
	gw, _, stop, err := startGateway(signalled, gateway.Tokens{GitHubURL: fakeGitHub.URL, Main: staticToken("t")},
		gateway.Settings{}, noCopies(t), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client, stopPulling := gatewayJobsClient(signalled, t, gw)
	t.Cleanup(stopPulling)
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), shutdownTimeout)
		defer cancel()
		if err := stop(stopCtx); err != nil {
			t.Error(err)
		}
	})
	signal()

	// When the engine posts a comment it sends regardless of the signal
	err = client.CreateComment(context.WithoutCancel(signalled), "acme/widgets", 5, "Looks good")

	// Then GitHub gets the comment and the post succeeds
	if err != nil || posted.Load() != 1 {
		t.Errorf("CreateComment = %v after %d posts, want nil after 1", err, posted.Load())
	}
}

func TestStartGateway_StopsWithoutWaitingOnAConnectionThatSentNothing(t *testing.T) {
	// Given a started gateway with a connection open to it on which nothing was sent
	_, url, stop, err := startGateway(t.Context(),
		gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticToken("t")}, gateway.Settings{}, noCopies(t), nil,
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(t.Context(), "tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// One second, well under the 5 seconds net/http's Shutdown waits on a connection that has sent nothing.
	stopCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	// When stopping the gateway within that second
	stopErr := stop(stopCtx)

	// Then it stops in time
	if stopErr != nil {
		t.Errorf("stop = %v, want nil", stopErr)
	}
}

func TestLocalWork_HidesGitHubsTokenVariablesTheIdentitiesAndTheMCPServersTokenEnvsFromAgents(t *testing.T) {
	// Given a config with an identity reading its token from ALTAIR_CREDENTIAL and an MCP server whose token is in
	// DOCS_TOKEN
	cfg := config.Config{
		Identities: map[string]config.Identity{"altair": {TokenEnv: "ALTAIR_CREDENTIAL"}},
		MCPServers: map[string]config.MCPServer{"docs": {URL: "https://docs.example.com/mcp", TokenEnv: "DOCS_TOKEN"}},
	}

	// When making the runner's work on this machine
	work := localWork(t.TempDir(), cfg, "http://127.0.0.1:1", slog.New(slog.DiscardHandler))

	// Then no agent's program gets GITHUB_TOKEN, GH_TOKEN, ALTAIR_CREDENTIAL or DOCS_TOKEN
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN", "ALTAIR_CREDENTIAL", "DOCS_TOKEN"} {
		if !slices.Contains(work.HiddenEnvs, name) {
			t.Errorf("HiddenEnvs = %v, want it to hold %s", work.HiddenEnvs, name)
		}
	}
}

func TestStart_ReturnsWhenItsListenerIsLostWhileARunIsLive(t *testing.T) {
	// Given a server on a home whose work item M-1 has a run held by a hanging claude
	started := filepath.Join(t.TempDir(), "started")
	fakeClaudeOnPath(t, "[ \"$2\" = ok ] && exit 0\ntouch '"+started+"'; exec sleep 60")
	_, _, _, opts := runHome(t)
	opts.jobLease = 3 * time.Second
	var lc net.ListenConfig
	inner, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := &losableListener{Listener: inner, conns: map[net.Conn]bool{}}
	done := make(chan int, 1)
	go func() {
		done <- serveHome(t.Context(), opts, func(string) (net.Listener, error) { return listener, nil },
			io.Discard, io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	waitForFile(t, started)

	// When the listener and every connection it accepted are lost
	listener.lose()

	// Then the server returns 1 instead of waiting for a gateway that can no longer reach it
	select {
	case code := <-done:
		if code != 1 {
			t.Errorf("serveHome = %d, want 1", code)
		}
	// The run's turn waits for the lease of a runner that can no longer report.
	case <-time.After(30 * time.Second):
		t.Fatal("serveHome did not return after its listener was lost")
	}
}

// losableListener is a listener that lose closes together with every connection it accepted.
type losableListener struct {
	net.Listener
	mu    sync.Mutex
	conns map[net.Conn]bool
	lost  bool
}

func (l *losableListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lost {
		_ = c.Close()
		return nil, net.ErrClosed
	}
	l.conns[c] = true
	return c, nil
}

func (l *losableListener) lose() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lost = true
	_ = l.Close()
	for c := range l.conns {
		_ = c.Close()
	}
}
