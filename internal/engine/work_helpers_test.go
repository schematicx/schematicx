package engine_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
)

// testGateway is a gateway.Server's copies served over httptest, as the binary serves them, reaching each repo's
// stand-in GitHub, and the engine's Remote, taking the engine's calls from a board of jobs. restart puts a new gateway
// over the same home folder in its place, taking from the same board.
type testGateway struct {
	url   string
	home  string
	board *gatewayjobs.Board
	feed  *jobFeed

	mu       sync.Mutex
	server   *gateway.Server
	stopPull func()
	api      string
	standIns map[string]string
	// github is the stand-in of GitHub's HTTP API the gateway's GitHub requests reach, "" for none.
	github string
	// fetchGate, when set, holds each fetch's pack until it is closed; arrived gets a value as each one waits.
	fetchGate chan struct{}
	arrived   chan struct{}
	// receives counts the packs runners handed in, each under refs/runs/.
	receives int
	// reads are the Authorizations of the read grants GrantRead gave, in order.
	reads []string
	// readIDs are the ids of those read grants.
	readIDs []string
}

// newTestGateway serves a gateway with its copies under <home>/gateway and no repo's stand-in set.
func newTestGateway(t *testing.T, home string) *testGateway {
	t.Helper()
	g := &testGateway{standIns: map[string]string{}, home: home, board: gatewayjobs.NewBoard()}
	jobs := httptest.NewServer(gatewayjobs.NewHandler(g.board, testJobsKey, slog.New(slog.DiscardHandler)))
	g.feed = &jobFeed{
		taker: &gatewayjobs.Taker{BaseURL: jobs.URL, Key: testJobsKey, HTTP: jobs.Client(), RetryWait: time.Millisecond},
		jobs:  make(chan gatewayjobs.Job),
	}
	feedCtx, stopFeed := context.WithCancel(context.WithoutCancel(t.Context()))
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		g.feed.feed(feedCtx)
	}()
	t.Cleanup(func() {
		g.mu.Lock()
		stop := g.stopPull
		g.mu.Unlock()
		stop()
		stopFeed()
		<-fed
		g.board.Close()
		jobs.Close()
	})
	api := httptest.NewServer(http.HandlerFunc(g.toGitHub))
	t.Cleanup(api.Close)
	g.api = api.URL
	g.restart(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			g.waitAtGate(r)
		}
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") && r.Method == http.MethodPost {
			g.mu.Lock()
			g.receives++
			g.mu.Unlock()
		}
		g.current().ServeHTTP(w, r)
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

// testJobsKey is the key the test gateway takes the engine's jobs with.
const testJobsKey = "test-jobs-key"

// jobFeed takes the engine's jobs from the board one at a time and gives each to the Pull that takes it next, so a
// gateway that starts again loses no job its earlier one had not yet taken.
type jobFeed struct {
	taker *gatewayjobs.Taker
	jobs  chan gatewayjobs.Job
}

func (f *jobFeed) feed(ctx context.Context) {
	for {
		j, ok, err := f.taker.Take(ctx)
		if err != nil || !ok {
			return
		}
		select {
		case f.jobs <- j:
		case <-ctx.Done():
			return
		}
	}
}

func (f *jobFeed) Announce(ctx context.Context, settings gatewayjobs.Settings) error {
	return f.taker.Announce(ctx, settings)
}

func (f *jobFeed) Take(ctx context.Context) (gatewayjobs.Job, bool, error) {
	select {
	case j := <-f.jobs:
		return j, true, nil
	case <-ctx.Done():
		return gatewayjobs.Job{}, false, nil
	}
}

func (f *jobFeed) Wanted(ctx context.Context, job gatewayjobs.Job) (bool, error) {
	return f.taker.Wanted(ctx, job)
}

func (f *jobFeed) Answer(ctx context.Context, job gatewayjobs.Job, answer gatewayjobs.Answer) (bool, error) {
	return f.taker.Answer(ctx, job, answer)
}

// restart puts a new gateway over g's home folder in the place of the one serving now, as a gateway's restart does:
// the one before takes no more jobs and ends those it took, and the new one takes the jobs from then on.
func (g *testGateway) restart(t *testing.T) {
	t.Helper()
	gw, err := gateway.New(gateway.Tokens{GitHubURL: g.api, Main: staticToken(testGitHubKey)}, gateway.Settings{},
		gateway.CopiesConfig{Dir: filepath.Join(g.home, "gateway"), URL: g.standIn}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	before := g.stopPull
	g.mu.Unlock()
	if before != nil {
		before()
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	pulled := make(chan error, 1)
	go func() { pulled <- gw.Pull(ctx, g.feed) }()
	var once sync.Once
	g.mu.Lock()
	defer g.mu.Unlock()
	g.server = gw
	g.stopPull = func() {
		once.Do(func() {
			stop()
			if err := <-pulled; err != nil {
				t.Errorf("Pull = %v", err)
			}
		})
	}
}

// forgetGrants removes the folder the gateway keeps the runs' grants in, so the next restart knows none of them.
func (g *testGateway) forgetGrants(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(g.home, "gateway", ".run-grants")); err != nil {
		t.Fatal(err)
	}
}

func (g *testGateway) current() *gateway.Server {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.server
}

func (g *testGateway) copies() *gateway.Copies { return g.current().Copies() }

func (g *testGateway) Push(ctx context.Context, repo string, runID int64, ref, branch, commit string) error {
	return g.copies().Push(ctx, repo, runID, ref, branch, commit)
}

func (g *testGateway) OriginDefaultBranch(ctx context.Context, repo string) (string, error) {
	return g.copies().DefaultBranch(ctx, repo)
}

// RunAuthorization is the Authorization header for git that a grant of run runID answers.
func (g *testGateway) RunAuthorization(runID int64) string { return g.copies().RunAuthorization(runID) }

func (g *testGateway) RunnerAuthorization() string { return g.copies().RunnerAuthorization() }

func (g *testGateway) GrantRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if err := g.copies().GrantRun(ctx, grant); err != nil {
		return "", err
	}
	return g.RunAuthorization(grant.RunID), nil
}

func (g *testGateway) RenewRun(ctx context.Context, grant factory.RunGrant) (string, error) {
	if err := g.copies().RenewRun(ctx, grant); err != nil {
		return "", err
	}
	return g.RunAuthorization(grant.RunID), nil
}

func (g *testGateway) EndRun(ctx context.Context, runID int64) error {
	return g.copies().EndRun(ctx, runID)
}

func (g *testGateway) EndAllRuns(ctx context.Context, keep []int64) error {
	return g.copies().EndAllRuns(ctx, keep)
}

func (g *testGateway) GrantRead(ctx context.Context, repo string, lifetime time.Duration) (string, string, error) {
	id, authorization, err := g.copies().GrantRead(ctx, repo, lifetime)
	if err == nil {
		g.mu.Lock()
		g.reads = append(g.reads, authorization)
		g.readIDs = append(g.readIDs, id)
		g.mu.Unlock()
	}
	return id, authorization, err
}

func (g *testGateway) EndRead(ctx context.Context, id string) error {
	return g.copies().EndRead(ctx, id)
}

// expireReads has the keys of the read grants GrantRead gave so far refused, as when their time ran out.
func (g *testGateway) expireReads(t *testing.T) {
	t.Helper()
	g.mu.Lock()
	ids := slices.Clone(g.readIDs)
	g.mu.Unlock()
	for _, id := range ids {
		if err := g.EndRead(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
}

// readsGranted are the Authorizations of the read grants GrantRead gave, in order.
func (g *testGateway) readsGranted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.reads)
}

// toGitHub passes a request of the gateway to the stand-in GitHub API set with setGitHub, answering 502 without one.
func (g *testGateway) toGitHub(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	target := g.github
	g.mu.Unlock()
	if target == "" {
		http.Error(w, "no stand-in GitHub", http.StatusBadGateway)
		return
	}
	u, err := url.Parse(target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	httputil.NewSingleHostReverseProxy(u).ServeHTTP(w, r)
}

// setGitHub makes the stand-in GitHub API at target the one the gateway's GitHub requests reach from now on.
func (g *testGateway) setGitHub(target string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.github = target
}

// engineClient is the engine's client of the gateway, holding its key, that puts its calls on the gateway's board.
func (g *testGateway) engineClient() *gateway.Client { return g.current().Client(g.board) }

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
