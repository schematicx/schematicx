package gateway_test

import (
	"encoding/base64"
	"net/http"
	"net/http/cgi" //nolint:gosec // httpoxy is fixed since Go 1.6.3, which drops the Proxy header
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
)

const (
	repo   = "acme/widget"
	ref    = "G-1"
	branch = "schematicx/G-1-label-the-button"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitTry(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func gitTry(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return string(out), err
}

func commit(t *testing.T, dir, message string) string {
	t.Helper()
	gitIn(t, dir, "-c", "user.name=test", "-c", "user.email=test", "commit", "--quiet", "--allow-empty", "-m", message)
	return strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))
}

// gitHub is a stand-in for GitHub: a folder of bare repos, each at <root>/<owner>/<repo>.git.
type gitHub struct {
	root string
}

// newGitHub makes a stand-in whose repo has one commit on main, and a clone of it to make more commits in.
func newGitHub(t *testing.T) (gh gitHub, clone string) {
	t.Helper()
	gh = gitHub{root: t.TempDir()}
	bare := gh.path(repo)
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, bare, "init", "--quiet", "--bare", "--initial-branch=main")
	clone = t.TempDir()
	gitIn(t, clone, "init", "--quiet", "--initial-branch=main")
	commit(t, clone, "init")
	gitIn(t, clone, "remote", "add", "origin", bare)
	gitIn(t, clone, "push", "--quiet", "-u", "origin", "main")
	return gh, clone
}

func (gh gitHub) path(name string) string { return filepath.Join(gh.root, name+".git") }

// serve serves the stand-in over git's HTTP protocol, answering 401 unless the request carries key as the
// gateway sends it.
func (gh gitHub) serve(t *testing.T, key string) *httptest.Server {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: git,
		Args: []string{"-c", "http.receivepack=true", "http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + gh.root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+key))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "no access", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func (gh gitHub) refs(t *testing.T) string {
	t.Helper()
	return refsOf(t, gh.path(repo))
}

func refsOf(t *testing.T, dir string) string {
	t.Helper()
	return gitIn(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")
}

func newGateway(t *testing.T, c gateway.CopiesConfig) *gateway.Copies {
	t.Helper()
	if c.Dir == "" {
		c.Dir = t.TempDir()
	}
	g, err := gateway.NewCopies(c)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// noCopies are copies of no repo.
func noCopies(t *testing.T) gateway.CopiesConfig {
	return gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return "" }}
}

// localGateway is a gateway serving repo alone, whose GitHub is gh's folder, reached without a key, served over HTTP.
func localGateway(t *testing.T, gh gitHub, c gateway.CopiesConfig) (g *gateway.Copies, copies, url string) {
	t.Helper()
	copies = t.TempDir()
	c.Dir = copies
	c.URL = func(name string) string {
		if name != repo {
			return ""
		}
		return gh.path(name)
	}
	g = newGateway(t, c)
	return g, copies, newServer(t, g) + "/" + repo + ".git"
}

func copyOf(copies string) string { return filepath.Join(copies, repo+".git") }

// pushAs pushes src to dst at url, sending run's id and key when key is not empty.
func pushAs(t *testing.T, clone, url string, run int64, key, src, dst string) (string, error) {
	t.Helper()
	args := []string{}
	if key != "" {
		args = append(args,
			"-c", "http.extraHeader="+gateway.RunHeader+": "+strconv.FormatInt(run, 10),
			"-c", "http.extraHeader="+gateway.RunKeyHeader+": "+key)
	}
	return gitTry(t, clone, append(args, "push", url, src+":"+dst)...)
}

// handIn hands commit in to the gateway as run, at refs/runs/<run>/work.
func handIn(t *testing.T, g *gateway.Copies, clone, url string, run int64, commit string) {
	t.Helper()
	if out, err := pushAs(t, clone, url, run, g.RunKey(run), commit, gateway.RunPlace(run)+"work"); err != nil {
		t.Fatalf("hand in %s as run %d: %v\n%s", commit, run, err, out)
	}
}

// newServer serves g's handler and returns its URL.
func newServer(t *testing.T, g *gateway.Copies) string {
	t.Helper()
	server := httptest.NewServer(g.Handler())
	t.Cleanup(server.Close)
	return server.URL
}
