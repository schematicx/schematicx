package engine_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
)

// testGateway is a gateway.Server's copies served over httptest, as the binary serves them, reaching each repo's
// stand-in GitHub.
type testGateway struct {
	*gateway.Copies
	url string

	mu       sync.Mutex
	standIns map[string]string
	// fetchGate, when set, holds each fetch's pack until it is closed; arrived gets a value as each one waits.
	fetchGate chan struct{}
	arrived   chan struct{}
}

// newTestGateway serves a gateway with its copies under <home>/gateway and no repo's stand-in set.
func newTestGateway(t *testing.T, home string) *testGateway {
	t.Helper()
	g := &testGateway{standIns: map[string]string{}}
	gw, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticToken(testGitHubKey)}, nil,
		gateway.CopiesConfig{Dir: filepath.Join(home, "gateway"), URL: g.standIn}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	g.Copies = gw.Copies()
	handler := gw
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			g.waitAtGate(r)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	g.url = server.URL
	return g
}

func (g *testGateway) waitAtGate(r *http.Request) {
	g.mu.Lock()
	gate, arrived := g.fetchGate, g.arrived
	g.mu.Unlock()
	if gate == nil {
		return
	}
	select {
	case arrived <- struct{}{}:
	default:
	}
	select {
	case <-gate:
	case <-r.Context().Done():
	}
}

// blockFetches makes the runners' fetches from the gateway wait until the returned release is called, which first
// waits for a fetch to arrive, so it cannot race ahead of it.
func (g *testGateway) blockFetches(t *testing.T) func() {
	t.Helper()
	gate, arrived := make(chan struct{}), make(chan struct{}, 1)
	g.mu.Lock()
	g.fetchGate, g.arrived = gate, arrived
	g.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			select {
			case <-arrived:
			case <-time.After(30 * time.Second):
				t.Error("no fetch reached the gateway")
			}
			close(gate)
		})
	}
	t.Cleanup(release)
	return release
}

// testGitHubKey is the key the test gateways send to GitHub.
const testGitHubKey = "test-github-key-7f3a9c"

func (g *testGateway) standIn(repo string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if url, ok := g.standIns[strings.ToLower(repo)]; ok {
		return url
	}
	return filepath.Join(os.TempDir(), "no-stand-in-for", repo)
}

// setStandIn makes url repo's place on GitHub from now on.
func (g *testGateway) setStandIn(repo, url string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.standIns[strings.ToLower(repo)] = url
}

// clone is repo's runner.Clone with the gateway as its origin and standIn as its place on GitHub.
func (g *testGateway) clone(repo, standIn, path string) runner.Clone {
	g.setStandIn(repo, standIn)
	return runner.Clone{Repo: repo, URL: g.url + gateway.GitPrefix + repo + ".git", Path: path}
}

// localWork is the runner's Work on home and clones, reaching origin with git as the binary does.
func localWork(home string, logger *slog.Logger, now func() time.Time, clones ...runner.Clone) *runner.Work {
	return &runner.Work{
		Home: home, Clones: clones, Logger: logger, Now: now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
}

// workOf is eng's Work, which the test fixtures set to a *runner.Work.
func workOf(t *testing.T, eng *engine.Engine) *runner.Work {
	t.Helper()
	w, ok := eng.Work.(*runner.Work)
	if !ok {
		t.Fatalf("engine's Work is %T, want a *runner.Work", eng.Work)
	}
	return w
}

// failTmpRemovalOf makes eng's removal of the folder name under <home>/tmp fail with err, as a filesystem refusing it
// would; other folders are removed as usual.
func failTmpRemovalOf(t *testing.T, eng *engine.Engine, name string, err error) {
	t.Helper()
	failTmpRemoval(t, eng, func(dir string) bool { return filepath.Base(dir) == name }, err)
}

// failEveryTmpRemoval makes eng's removal of any folder that exists under <home>/tmp fail with err, as a filesystem
// refusing it would; making a new folder there still works.
func failEveryTmpRemoval(t *testing.T, eng *engine.Engine, err error) {
	t.Helper()
	failTmpRemoval(t, eng, func(string) bool { return true }, err)
}

func failTmpRemoval(t *testing.T, eng *engine.Engine, refused func(dir string) bool, err error) {
	t.Helper()
	workOf(t, eng).RemoveTree = func(home, dir string) error {
		if _, statErr := os.Lstat(dir); statErr == nil && refused(dir) {
			return err
		}
		return runner.RemoveTmpDir(home, dir)
	}
}

// beforeTmpRemovalOf makes eng call before right before it removes the folder name under <home>/tmp.
func beforeTmpRemovalOf(t *testing.T, eng *engine.Engine, name string, before func()) {
	t.Helper()
	workOf(t, eng).RemoveTree = func(home, dir string) error {
		if filepath.Base(dir) == name {
			before()
		}
		return runner.RemoveTmpDir(home, dir)
	}
}
