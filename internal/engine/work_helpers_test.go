package engine_test

import (
	"context"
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
	// receives counts the packs runners handed in, each under refs/runs/.
	receives int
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
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") && r.Method == http.MethodPost {
			g.mu.Lock()
			g.receives++
			g.mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	g.url = server.URL
	return g
}

// received is how many packs runners handed in.
func (g *testGateway) received() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.receives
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

// works holds the *runner.Work of each engine a test made, which its runner works on; the engine itself knows only
// its repos.
var works sync.Map

// setWork makes work the Work of eng's runners until the test ends.
func setWork(t *testing.T, eng *engine.Engine, work *runner.Work) {
	t.Helper()
	works.Store(eng, work)
	t.Cleanup(func() { works.Delete(eng) })
}

// runJobs runs the runner's Local on eng's Work as the binary does, with places places, taking eng's turns as jobs and
// extending their leases three times a JobLease, until the test ends or the returned stop is called, which waits for
// its turns to end. It returns once the runner has announced itself.
func runJobs(t *testing.T, eng *engine.Engine, places int) (stop func()) {
	t.Helper()
	return runJobsThrough(t, eng, places, eng)
}

// runJobsThrough is runJobs with the runner reaching eng through through, which wraps eng.
func runJobsThrough(t *testing.T, eng *engine.Engine, places int, through runner.Jobs) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	jobs := &announcing{Jobs: through, announced: make(chan struct{})}
	local := &runner.Local{
		Jobs: jobs, Work: workOf(t, eng), Places: places, Logger: eng.Logger, ExtendEvery: eng.JobLease / 3,
	}
	done := make(chan error, 1)
	go func() { done <- local.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run jobs: %v", err)
		}
	})
	t.Cleanup(stop)
	select {
	case <-jobs.announced:
	case err := <-done:
		t.Fatalf("the runner ended before it announced itself: %v", err)
	}
	return stop
}

// announcing are Jobs that close announced once an announcement was taken. They announce every provider available:
// the tests set the agents' programs after the runner started, and a turn whose program is missing fails at its start.
type announcing struct {
	runner.Jobs
	announced chan struct{}
	once      sync.Once
}

func (a *announcing) Announce(ctx context.Context, holder string, announcement runner.Announcement) error {
	announcement.Unavailable = nil
	err := a.Jobs.Announce(ctx, holder, announcement)
	if err == nil {
		a.once.Do(func() { close(a.announced) })
	}
	return err
}

// setPlaces runs f's runner again with places places, which replace those it announced, as max_working would.
func (f *fixture) setPlaces(t *testing.T, places int) {
	t.Helper()
	f.stopJobs()
	f.stopJobs = runJobs(t, f.engine, places)
}

// restartJobs stops the runner of f's engine, as a restart ends the process it ran in, and runs one of places places
// on the same Work for restarted.
func restartJobs(t *testing.T, f fixture, restarted *engine.Engine, places int) {
	t.Helper()
	setWork(t, restarted, workOf(t, f.engine))
	f.stopJobs()
	runJobs(t, restarted, places)
}

// workOf is the Work of eng's runners, which setWork set.
func workOf(t *testing.T, eng *engine.Engine) *runner.Work {
	t.Helper()
	v, _ := works.Load(eng)
	w, ok := v.(*runner.Work)
	if !ok {
		t.Fatal("the engine has no Work set")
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
