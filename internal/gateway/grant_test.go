package gateway_test

import (
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

const otherRepo = "acme/other"

// fakeClock is a clock that moves only when told to.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// countedGateway is a gateway serving repo and otherRepo from a stand-in GitHub reached over HTTP, on clock, and the
// count of the requests that reached the stand-in.
func countedGateway(t *testing.T, clock *fakeClock) (*gateway.Copies, *atomic.Int64) {
	t.Helper()
	gh, work := newGitHub(t)
	gitIn(t, gh.root, "init", "--quiet", "--bare", "--initial-branch=main", gh.path(otherRepo))
	gitIn(t, work, "push", "--quiet", gh.path(otherRepo), "main")
	inner := gh.handler(t, "key")
	var calls atomic.Int64
	standIn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(standIn.Close)
	g := newGateway(t, gateway.CopiesConfig{
		URL:   func(r string) string { return standIn.URL + "/" + r + ".git" },
		Token: staticTokenSource("key"), Now: clock.Now,
	})
	return g, &calls
}

// fetchStart sends the first request of a fetch of repo to g with authorization, "" for none.
func fetchStart(t *testing.T, g *gateway.Copies, authorization string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://localhost"+gateway.GitPrefix+repo+".git/info/refs?service=git-upload-pack", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	gateway.ServerOf(g).ServeHTTP(rec, req)
	return rec
}

func basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

func TestHandler_RefusesAFetchWithoutAGrantedRunsKey(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// given grants and ends runs on g, and returns the Authorization of the fetch of repo.
		given  func(t *testing.T, g *gateway.Copies, clock *fakeClock) string
		reason string
	}{
		{
			name: "without a key",
			given: func(t *testing.T, g *gateway.Copies, _ *fakeClock) string {
				grantRun(t, g, 1)
				return ""
			},
			reason: "refused the key: no key",
		},
		{
			name: "with another run's key",
			given: func(t *testing.T, g *gateway.Copies, _ *fakeClock) string {
				grantRun(t, g, 1)
				grantRun(t, g, 2)
				return basic("1", g.RunKey(2))
			},
			reason: "refused the key: wrong key",
		},
		{
			name: "of another repo than the run's",
			given: func(t *testing.T, g *gateway.Copies, _ *fakeClock) string {
				if err := g.GrantRun(t.Context(), factory.RunGrant{RunID: 1, Repo: otherRepo}); err != nil {
					t.Fatal(err)
				}
				return g.RunAuthorization(1)
			},
			reason: "run 1 may reach " + otherRepo + " alone, not " + repo,
		},
		{
			name: "after the run ended",
			given: func(t *testing.T, g *gateway.Copies, _ *fakeClock) string {
				grantRun(t, g, 1)
				if err := g.EndRun(t.Context(), 1); err != nil {
					t.Fatal(err)
				}
				return g.RunAuthorization(1)
			},
			reason: "run 1 has ended",
		},
		{
			name: "after the grant's time limit",
			given: func(t *testing.T, g *gateway.Copies, clock *fakeClock) string {
				grant := factory.RunGrant{RunID: 1, Repo: repo, Until: clock.Now().Add(time.Hour)}
				if err := g.GrantRun(t.Context(), grant); err != nil {
					t.Fatal(err)
				}
				clock.advance(time.Hour)
				return g.RunAuthorization(1)
			},
			reason: "run 1 has ended or reached its time limit",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a gateway whose stand-in GitHub counts its requests, and a fetch's key as the case says
			clock := &fakeClock{now: start}
			g, calls := countedGateway(t, clock)
			authorization := tt.given(t, g, clock)

			// When a runner starts a fetch of repo with it
			rec := fetchStart(t, g, authorization)

			// Then it is answered 403 saying why, and GitHub got no request
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tt.reason) {
				t.Errorf("answer = %d %q, want 403 saying %q", rec.Code, rec.Body.String(), tt.reason)
			}
			if n := calls.Load(); n != 0 {
				t.Errorf("GitHub got %d requests, want none", n)
			}
		})
	}
}

func TestHandler_RefusesAPackRequestWithoutAGrantedRunsKey(t *testing.T) {
	t.Parallel()

	// Given a copy of repo, and run 1, which has ended
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	if err := g.Update(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	grantRun(t, g, 1)
	if err := g.EndRun(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost"+gateway.GitPrefix+repo+".git/git-upload-pack",
		strings.NewReader("0000"))
	req.Header.Set("Authorization", g.RunAuthorization(1))
	rec := httptest.NewRecorder()

	// When a runner asks for a pack with run 1's key
	gateway.ServerOf(g).ServeHTTP(rec, req)

	// Then it is answered 403
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

func TestHandler_ServesAFetchOfTheRunsRepoWithItsKey(t *testing.T) {
	t.Parallel()

	// Given run 1 granted repo
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	grantRun(t, g, 1)
	url := newServer(t, g) + "/" + repo + ".git"

	// When a runner fetches repo with run 1's key
	out, err := gitTry(t, t.TempDir(), append(asRun(g, 1), "ls-remote", url)...)
	// Then it gets the repo's main
	if err != nil {
		t.Fatalf("ls-remote: %v\n%s", err, out)
	}
	if !strings.Contains(out, "refs/heads/main") {
		t.Errorf("ls-remote = %q, want it to list main", out)
	}
}

func TestHandler_ServesAFetchWithTheRunnersKey(t *testing.T) {
	t.Parallel()

	// Given a gateway with no run granted
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})

	// When the runner starts a fetch of repo with its own key
	rec := fetchStart(t, g, g.RunnerAuthorization())

	// Then it is served
	if rec.Code != http.StatusOK {
		t.Errorf("answer = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

func TestHandler_RefusesAPushWithTheRunnersKey(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")

	// When the commit is pushed with the runner's own key
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+g.RunnerAuthorization(),
		"push", url, head+":refs/runs/1/work")

	// Then it is answered 403
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("push = %v\n%s, want it answered 403", err, out)
	}
}

func TestHandler_RefusesAPushOfARunWhoseGrantIsOver(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		over func(t *testing.T, g *gateway.Copies, clock *fakeClock)
	}{
		{name: "ended", over: func(t *testing.T, g *gateway.Copies, _ *fakeClock) {
			if err := g.EndRun(t.Context(), 1); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "past its time limit", over: func(_ *testing.T, _ *gateway.Copies, clock *fakeClock) {
			clock.advance(2 * time.Hour)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given run 1, granted repo for an hour, which handed a commit in, and whose grant is then over
			clock := &fakeClock{now: start}
			gh, work := newGitHub(t)
			g, copies, url := localGateway(t, gh, gateway.CopiesConfig{Now: clock.Now})
			if err := g.GrantRun(t.Context(), factory.RunGrant{RunID: 1, Repo: repo, Until: start.Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			if out, err := pushAs(t, work, url, 1, g.RunKey(1), commit(t, work, "first"), "refs/runs/1/work"); err != nil {
				t.Fatalf("first push: %v\n%s", err, out)
			}
			head := commit(t, work, "next")
			before := refsOf(t, copyOf(copies))
			tt.over(t, g, clock)

			// When the run pushes again with its key
			out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")

			// Then it is answered 403 and the copy's refs are as they were
			if err == nil || !strings.Contains(out, "403") {
				t.Errorf("push = %v\n%s, want it answered 403", err, out)
			}
			if after := refsOf(t, copyOf(copies)); after != before {
				t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

func TestServer_GrantsAndEndsARunForItsClient(t *testing.T) {
	t.Parallel()

	// Given a gateway server keeping copies of repo, and its client
	gh, _ := newGitHub(t)
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")}, gateway.Settings{},
		gateway.CopiesConfig{Dir: t.TempDir(), URL: func(name string) string {
			if name != repo {
				return ""
			}
			return gh.path(name)
		}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)
	client := engineClient(t, server)
	url := served.URL + gateway.GitPrefix + repo + ".git"
	fetch := func() error {
		_, err := gitTry(t, t.TempDir(), append(asRun(server.Copies(), 7), "ls-remote", url)...)
		return err
	}

	// When the client grants run 7 repo, run 7 fetches, the client ends the run, and run 7 fetches again
	grant := factory.RunGrant{RunID: 7, Repo: repo, Tools: []string{"Edit"}, Until: time.Now().Add(time.Hour)}
	if _, err := client.GrantRun(t.Context(), grant); err != nil {
		t.Fatalf("GrantRun() = %v", err)
	}
	granted := fetch()
	if err := client.EndRun(t.Context(), 7); err != nil {
		t.Fatalf("EndRun() = %v", err)
	}
	ended := fetch()

	// Then the first fetch is served and the second refused
	if granted != nil {
		t.Errorf("fetch while granted = %v, want it served", granted)
	}
	if ended == nil {
		t.Error("fetch after the end succeeded, want it refused")
	}
}

func TestServer_RefusesAGrantOfARepoThatIsNoOwnerRepo(t *testing.T) {
	t.Parallel()

	// Given a gateway server keeping copies, and its client
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1", Main: staticTokenSource("t")}, gateway.Settings{},
		noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When the client grants run 3 a repo name that is not owner/repo
	_, err = client.GrantRun(t.Context(), factory.RunGrant{RunID: 3, Repo: "no-slash"})

	// Then the grant fails with the gateway's message
	if err == nil || !strings.Contains(err.Error(), strconv.Quote("no-slash")) {
		t.Errorf("GrantRun() = %v, want the gateway's message naming the repo", err)
	}
}

func TestHandler_LetsARunWithNoRepoFetchEachServedRepoAndNoOther(t *testing.T) {
	t.Parallel()

	// Given run 1 of a work item with no repo, granted to read repo and otherRepo
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})
	if err := g.GrantRun(t.Context(), factory.RunGrant{RunID: 1, ReadRepos: []string{repo, otherRepo}}); err != nil {
		t.Fatal(err)
	}
	server := newServer(t, g)

	// When the run fetches repo, otherRepo and a repo it may not read
	var fetched []string
	for _, r := range []string{repo, otherRepo} {
		out, err := gitTry(t, t.TempDir(), append(asRun(g, 1), "ls-remote", server+"/"+r+".git")...)
		if err != nil {
			t.Fatalf("ls-remote %s: %v\n%s", r, err, out)
		}
		if strings.Contains(out, "refs/heads/main") {
			fetched = append(fetched, r)
		}
	}
	out, err := gitTry(t, t.TempDir(), append(asRun(g, 1), "ls-remote", server+"/acme/secret.git")...)

	// Then it gets each read repo's main, and the other repo is answered 403
	if len(fetched) != 2 {
		t.Errorf("fetched main of %v, want %s and %s", fetched, repo, otherRepo)
	}
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("ls-remote acme/secret = %v\n%s, want it answered 403", err, out)
	}
}

func TestServer_RefusesAGrantOfARepoThatAlsoNamesReposToRead(t *testing.T) {
	t.Parallel()

	// Given a gateway
	g, _ := countedGateway(t, &fakeClock{now: time.Now()})

	// When a run is granted repo and repos to read
	err := g.GrantRun(t.Context(), factory.RunGrant{RunID: 1, Repo: repo, ReadRepos: []string{otherRepo}})

	// Then the grant is refused
	if err == nil {
		t.Error("GrantRun = nil, want a refusal")
	}
}

// endAllFailingForRun2 are copies over dir holding runs 1 and 2, whose EndAllRuns could not write run 2's end because
// its file could not be written, which stays so until the test calls writable; it returns that first EndAllRuns' error.
func endAllFailingForRun2(t *testing.T, dir string) (g *gateway.Copies, writable func(), firstErr error) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	gh, _ := newGitHub(t)
	g = newGateway(t, gateway.CopiesConfig{Dir: dir, URL: func(string) string { return gh.path(repo) }})
	grantRun(t, g, 1)
	grantRun(t, g, 2)
	file := filepath.Join(dir, ".run-grants", "2.json")
	if err := os.Chmod(file, 0o400); err != nil {
		t.Fatal(err)
	}
	writable = func() {
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(file, 0o600) })
	return g, writable, g.EndAllRuns(t.Context(), nil)
}

func TestCopies_EndAllRunsFailsAgainForARunWhoseEndItCouldNotWrite(t *testing.T) {
	t.Parallel()

	// Given copies whose EndAllRuns failed to write run 2's end, and run 2's file still cannot be written
	g, _, firstErr := endAllFailingForRun2(t, t.TempDir())

	// When the engine ends every run again
	err := g.EndAllRuns(t.Context(), nil)

	// Then both ends fail, naming run 2
	if firstErr == nil || !strings.Contains(firstErr.Error(), "run 2") {
		t.Errorf("first EndAllRuns = %v, want an error naming run 2", firstErr)
	}
	if err == nil || !strings.Contains(err.Error(), "run 2") {
		t.Errorf("second EndAllRuns = %v, want an error naming run 2", err)
	}
}

func TestCopies_EndAllRunsKeepsTheEndOfARunWhoseEndItCouldNotWriteOnceItCan(t *testing.T) {
	t.Parallel()

	// Given copies over a home folder whose EndAllRuns failed to write run 2's end, and run 2's file writable again
	dir := t.TempDir()
	g, writable, _ := endAllFailingForRun2(t, dir)
	writable()

	// When the engine ends every run again, and new copies start over the same home folder
	err := g.EndAllRuns(t.Context(), nil)
	after := newGateway(t, gateway.CopiesConfig{Dir: dir, URL: func(string) string { return repo }})
	renewErr := after.RenewRun(t.Context(),
		factory.RunGrant{RunID: 2, Repo: repo, Branch: branch, Tools: []string{"open_pr", "push_branch"}})

	// Then the end succeeds, and the new copies hold no grant of run 2 to renew
	if err != nil {
		t.Errorf("EndAllRuns = %v, want nil", err)
	}
	if renewErr == nil || !strings.Contains(renewErr.Error(), "ended") {
		t.Errorf("RenewRun of run 2 after the restart = %v, want it refused as ended", renewErr)
	}
}
