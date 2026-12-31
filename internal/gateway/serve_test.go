package gateway_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
)

func TestHandler_AcceptsAPushToTheRunsPlace(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	grantRun(t, g, 7)

	// When run 7 hands the commit in with its key
	out, err := pushAs(t, work, url, 7, g.RunKey(7), head, "refs/runs/7/turn-1")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/7/turn-1")); got != head {
		t.Errorf("refs/runs/7/turn-1 = %s, want %s", got, head)
	}
}

func TestHandler_AcceptsAPushWithTheRunAuthorization(t *testing.T) {
	t.Parallel()

	// Given a gateway and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	grantRun(t, g, 7)

	// When run 7 hands the commit in with its RunAuthorization as the Authorization header
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+g.RunAuthorization(7),
		"push", url, head+":refs/runs/7/turn-1")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/7/turn-1")); got != head {
		t.Errorf("refs/runs/7/turn-1 = %s, want %s", got, head)
	}
}

func TestHandler_RefusesAPushWithAnotherRunsAuthorization(t *testing.T) {
	t.Parallel()

	// Given a gateway with run 8 granted and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	handIn(t, g, work, url, 1, commit(t, work, "handed in"))
	grantRun(t, g, 8)
	head := commit(t, work, "next")
	before := refsOf(t, copyOf(copies))

	// When run 8's authorization is sent for a push to run 7's place
	out, err := gitTry(t, work, "-c", "http.extraHeader=Authorization: "+g.RunAuthorization(8),
		"push", url, head+":refs/runs/7/turn-1")

	// Then the push is answered 403 and the copy's refs are as they were
	if err == nil || !strings.Contains(out, "403") {
		t.Errorf("push = %v\n%s, want it answered 403", err, out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestHandler_RefusesAPushOutsideTheRunsPlaceAndChangesNoRef(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  int64
		key  func(g *gateway.Copies) string
		src  string
		dst  string
	}{
		{name: "main", run: 1, dst: "refs/heads/main"},
		{name: "a work item's branch", run: 1, dst: "refs/heads/" + branch},
		{name: "another run's place with this run's key", run: 1, dst: "refs/runs/2/work"},
		{name: "this run's key sent as another run's", run: 2, dst: "refs/runs/2/work"},
		{name: "a wrong key", run: 1, key: func(*gateway.Copies) string { return "0123abcd" }, dst: "refs/runs/1/other"},
		{name: "no key", run: 1, key: func(*gateway.Copies) string { return "" }, dst: "refs/runs/1/other"},
		{name: "a deletion of the run's own ref", run: 1, src: "-", dst: "refs/runs/1/work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Given a copy that holds a commit run 1 handed in, and a new commit in the runner's clone
			gh, work := newGitHub(t)
			g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
			handIn(t, g, work, url, 1, commit(t, work, "handed in"))
			head := commit(t, work, "next")
			before := refsOf(t, copyOf(copies))
			key := g.RunKey(1)
			if tt.key != nil {
				key = tt.key(g)
			}
			src := head
			if tt.src == "-" {
				src = ""
			}

			// When the runner pushes it
			out, err := pushAs(t, work, url, tt.run, key, src, tt.dst)

			// Then the push is answered 403 and the copy's refs are as they were
			if err == nil || !strings.Contains(out, "403") {
				t.Errorf("push = %v\n%s, want it answered 403", err, out)
			}
			if after := refsOf(t, copyOf(copies)); after != before {
				t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

const hook = "#!/bin/sh\ntouch \"${GIT_DIR:-.}/hooked-$(basename \"$0\")\"\n"

var hookNames = []string{
	"pre-receive", "update", "post-receive", "post-update", "reference-transaction", "push-to-checkout", "pre-push",
}

func writeHooks(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range hookNames {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(hook), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func hookedFiles(t *testing.T, roots ...string) []string {
	t.Helper()
	var found []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(filepath.Base(path), "hooked-") {
				found = append(found, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func TestHandler_RunsNoHookOfTheRunnerTheRepoOrTheCopy(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with hooks committed in .githooks and set as core.hooksPath, and hooks in the copy
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	gitAsRun1(t, g, t.TempDir(), "ls-remote", url)
	writeHooks(t, filepath.Join(copyOf(copies), "hooks"))
	writeHooks(t, filepath.Join(work, ".githooks"))
	gitIn(t, work, "config", "core.hooksPath", ".githooks")
	gitIn(t, work, "checkout", "--quiet", "-b", branch)
	gitIn(t, work, "add", ".githooks")
	head := commit(t, work, "add hooks")

	// When the run hands the commit in and the gateway pushes it to GitHub
	handIn(t, g, work, url, 1, head)
	if err := g.Push(t.Context(), repo, 1, ref, branch, head); err != nil {
		t.Fatalf("Push() = %v", err)
	}

	// Then no hook wrote a file on the gateway's side or GitHub's
	if found := hookedFiles(t, copies, gh.root); len(found) != 0 {
		t.Errorf("hooks ran: %v", found)
	}
}

func TestHandler_RefusesAnObjectThatFailsFsck(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with a commit whose committer date is not a date
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	gitAsRun1(t, g, t.TempDir(), "ls-remote", url)
	tree := strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD^{tree}"))
	bad := filepath.Join(t.TempDir(), "commit")
	content := "tree " + tree + "\nauthor A <a@example.com> 1 +0000\ncommitter C <c@example.com> soon +0000\n\nbad\n"
	if err := os.WriteFile(bad, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(gitIn(t, work, "hash-object", "-t", "commit", "--literally", "-w", bad))
	before := refsOf(t, copyOf(copies))

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")

	// Then the push is refused and the copy's refs are as they were
	if err == nil {
		t.Errorf("push succeeded, want it refused:\n%s", out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// noisyCommit commits size bytes that do not compress in clone and returns the commit.
func noisyCommit(t *testing.T, clone string, size int) string {
	t.Helper()
	noise := make([]byte, size)
	random := rand.NewChaCha8([32]byte{1})
	_, _ = random.Read(noise)
	if err := os.WriteFile(filepath.Join(clone, "noise"), noise, 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, clone, "add", "noise")
	return commit(t, clone, "noise")
}

func TestHandler_AcceptsAPushLargerThanGitsPostBuffer(t *testing.T) {
	t.Parallel()

	// Given a runner's clone with a commit of 4 MiB that does not compress, which git sends chunked
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	head := noisyCommit(t, work, 4<<20)

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")
	// Then the copy has it at the run's place
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/runs/1/work")); got != head {
		t.Errorf("refs/runs/1/work = %s, want %s", got, head)
	}
}

func TestHandler_RefusesAPackAboveTheLimit(t *testing.T) {
	t.Parallel()

	// Given a gateway that takes packs of up to 64 KiB, and a runner's clone with a commit of 4 MiB that does not
	// compress
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{MaxPushSize: 64 << 10})
	grantRun(t, g, 1)
	gitAsRun1(t, g, t.TempDir(), "ls-remote", url)
	head := noisyCommit(t, work, 4<<20)
	before := refsOf(t, copyOf(copies))

	// When the run hands it in
	out, err := pushAs(t, work, url, 1, g.RunKey(1), head, "refs/runs/1/work")

	// Then the push is refused and the copy's refs are as they were
	if err == nil {
		t.Errorf("push succeeded, want it refused:\n%s", out)
	}
	if after := refsOf(t, copyOf(copies)); after != before {
		t.Errorf("the copy's refs changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// countingReader counts the bytes read from r.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestHandler_RefusesACommandListAboveTheLimitBeforeReadingItAll(t *testing.T) {
	t.Parallel()

	// Given a copy of the repo, and a push request of 8 MiB of commands for the run's place and no flush
	gh, _ := newGitHub(t)
	g, _, _ := localGateway(t, gh, gateway.CopiesConfig{})
	if err := g.Update(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	grantRun(t, g, 1)
	zero, one := strings.Repeat("0", 40), strings.Repeat("1", 40)
	payload := zero + " " + one + " refs/runs/1/work\n"
	command := fmt.Sprintf("%04x", len(payload)+4) + payload
	body := &countingReader{r: strings.NewReader(strings.Repeat(command, (8<<20)/len(command)))}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://localhost"+gateway.GitPrefix+repo+".git/git-receive-pack", body)
	req.Header.Set(gateway.RunHeader, "1")
	req.Header.Set(gateway.RunKeyHeader, g.RunKey(1))
	rec := httptest.NewRecorder()

	// When the gateway takes the request
	gateway.ServerOf(g).ServeHTTP(rec, req)

	// Then it is refused as too large, with no more than about 1 MiB of it read
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
	if body.n > 1<<20+64<<10 {
		t.Errorf("read %d bytes of the request, want about 1 MiB at most", body.n)
	}
}

func TestServer_ServesItsCopiesUnderGitToARunWithoutTheGatewaysKey(t *testing.T) {
	t.Parallel()

	// Given a gateway server keeping a copy of the repo, and a runner's clone with a new commit
	gh, work := newGitHub(t)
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
	head := commit(t, work, "work")
	grantRun(t, server.Copies(), 7)

	// When run 7 hands the commit in at the server's git address with its run's key alone
	out, err := pushAs(t, work, served.URL+gateway.GitPrefix+repo+".git", 7, server.Copies().RunKey(7), head,
		"refs/runs/7/turn-1")
	// Then the copy takes it
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
}

func TestServer_RefusesARequestForAHostThatIsNotLocalBeforeMakingACopy(t *testing.T) {
	t.Parallel()

	// Given a gateway serving repo, which has no copy of it yet
	gh, _ := newGitHub(t)
	copies := t.TempDir()
	server, err := gateway.New(gateway.Tokens{GitHubURL: "http://127.0.0.1:1"}, gateway.Settings{}, gateway.CopiesConfig{
		Dir: copies, URL: func(string) string { return gh.path(repo) },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewServer(server)
	t.Cleanup(served.Close)

	// When a fetch's first request names another host, as a web page rebound to this machine sends it
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		served.URL+gateway.GitPrefix+repo+".git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example"
	resp, err := served.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then it is answered 421 and no copy is made
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("status = %d, want 421", resp.StatusCode)
	}
	if _, err := os.Stat(copyOf(copies)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy is there (%v), want none", err)
	}
}

func TestHandler_ListsNoRunRefsToAFetch(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	handIn(t, g, work, url, 1, commit(t, work, "work"))

	// When a runner lists the gateway's refs
	out := gitAsRun1(t, g, work, "ls-remote", url)

	// Then no run's ref is among them
	if strings.Contains(out, "refs/runs/") {
		t.Errorf("ls-remote lists run refs:\n%s", out)
	}
}

func TestDropRunRefs_RemovesTheRefsOfARunThatEnded(t *testing.T) {
	t.Parallel()

	// Given a copy with a commit run 1 handed in before it ended
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	handIn(t, g, work, url, 1, commit(t, work, "work"))
	if err := g.EndRun(t.Context(), 1); err != nil {
		t.Fatal(err)
	}

	// When the gateway starts again on the same copies and drops the run refs
	again := newGateway(t, gateway.CopiesConfig{Dir: copies, URL: func(string) string { return gh.path(repo) }})
	if err := again.DropRunRefs(t.Context()); err != nil {
		t.Fatalf("DropRunRefs() = %v", err)
	}

	// Then the copy has no run refs
	if refs := gitIn(t, copyOf(copies), "for-each-ref", "refs/runs/"); refs != "" {
		t.Errorf("run refs = %q, want none", refs)
	}
}

func TestDropRunRefs_RemovesTheRefsOfARunWhoseTimeLimitPassedWhileTheGatewayWasAway(t *testing.T) {
	t.Parallel()

	// Given a copy with a commit run 1 handed in under a grant with an hour left, whose end never came
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	handIn(t, g, work, url, 1, commit(t, work, "work"))
	limit := time.Now().Add(time.Hour)
	grant := factory.RunGrant{
		RunID: 1, Repo: repo, Branch: branch, Tools: []string{"open_pr", "push_branch"}, Until: limit,
	}
	if err := g.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}

	// When the gateway starts again on the same copies at the time limit and drops the run refs
	again := newGateway(t, gateway.CopiesConfig{
		Dir: copies, URL: func(string) string { return gh.path(repo) }, Now: func() time.Time { return limit },
	})
	if err := again.DropRunRefs(t.Context()); err != nil {
		t.Fatalf("DropRunRefs() = %v", err)
	}

	// Then the copy has no run refs
	if refs := gitIn(t, copyOf(copies), "for-each-ref", "refs/runs/"); refs != "" {
		t.Errorf("run refs = %q, want none", refs)
	}
}

func TestHandler_RefusesAHandInOfARunWithNoRepo(t *testing.T) {
	t.Parallel()

	// Given run 7 of a work item with no repo, granted to read repo, and a runner's clone with a new commit
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	head := commit(t, work, "work")
	if err := g.GrantRun(t.Context(), factory.RunGrant{RunID: 7, ReadRepos: []string{repo}}); err != nil {
		t.Fatal(err)
	}

	// When run 7 hands the commit in to repo at its place with its key
	out, err := pushAs(t, work, url, 7, g.RunKey(7), head, "refs/runs/7/turn-1")

	// Then it is answered 403, saying the work item has no repo yet, and the copy has no such ref
	if err == nil || !strings.Contains(out, "403") || !strings.Contains(out, "no repo yet") {
		t.Errorf("push = %v\n%s, want it answered 403 saying the work item has no repo yet", err, out)
	}
	if _, err := gitTry(t, copyOf(copies), "rev-parse", "--verify", "--quiet", "refs/runs/7/turn-1"); err == nil {
		t.Error("the copy has refs/runs/7/turn-1, want no such ref")
	}
}

func TestDropRunRefs_KeepsTheCommitARunningRunHandedInForItsPushAfterARestart(t *testing.T) {
	t.Parallel()

	// Given a commit run 1 handed in under a grant with an hour left, and a gateway started again on the same copies that
	// dropped the run refs
	gh, work := newGitHub(t)
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	sha := commit(t, work, "work")
	handIn(t, g, work, url, 1, sha)
	grant := factory.RunGrant{
		RunID: 1, Repo: repo, Branch: branch, Tools: []string{"open_pr", "push_branch"}, Until: time.Now().Add(time.Hour),
	}
	if err := g.GrantRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	again := newGateway(t, gateway.CopiesConfig{Dir: copies, URL: func(string) string { return gh.path(repo) }})
	if err := again.DropRunRefs(t.Context()); err != nil {
		t.Fatalf("DropRunRefs() = %v", err)
	}

	// When the engine, which went on meanwhile, renews the run's grant and asks for the push
	if err := again.RenewRun(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	err := again.Push(t.Context(), repo, 1, ref, branch, sha)

	// Then the commit is on GitHub's branch
	got := strings.TrimSpace(gitIn(t, gh.path(repo), "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch))
	if err != nil || got != sha {
		t.Errorf("Push = %v with GitHub's branch at %q, want nil and %s", err, got, sha)
	}
}
