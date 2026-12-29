package gateway_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schematicx/schematicx/internal/gateway"
)

func TestHandler_FetchMakesTheCopyOnTheFirstRequest(t *testing.T) {
	t.Parallel()

	// Given a gateway with no copy of a repo GitHub has
	gh, work := newGitHub(t)
	main := strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD"))
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)

	// When a runner clones the repo from the gateway with run 1's key
	clone := filepath.Join(t.TempDir(), "clone")
	gitAsRun1(t, g, t.TempDir(), "clone", "--quiet", url, clone)

	// Then the clone and the new copy have GitHub's main
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "HEAD")); got != main {
		t.Errorf("clone's HEAD = %s, want %s", got, main)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/heads/main")); got != main {
		t.Errorf("copy's main = %s, want %s", got, main)
	}
}

func TestHandler_FetchBringsTheCopyUpToDateWithGitHub(t *testing.T) {
	t.Parallel()

	// Given a copy made before GitHub's main moved on
	gh, work := newGitHub(t)
	g, _, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	clone := filepath.Join(t.TempDir(), "clone")
	gitAsRun1(t, g, t.TempDir(), "clone", "--quiet", url, clone)
	next := commit(t, work, "next")
	gitIn(t, work, "push", "--quiet", "origin", "main")

	// When the runner fetches from the gateway again
	gitAsRun1(t, g, clone, "fetch", "--quiet", "origin")

	// Then it gets GitHub's new main
	if got := strings.TrimSpace(gitIn(t, clone, "rev-parse", "origin/main")); got != next {
		t.Errorf("origin/main = %s, want %s", got, next)
	}
}

func TestHandler_FetchMakesTheCopyAgainAfterItWasDeleted(t *testing.T) {
	t.Parallel()

	// Given a copy that was made and then deleted
	gh, work := newGitHub(t)
	main := strings.TrimSpace(gitIn(t, work, "rev-parse", "HEAD"))
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	gitAsRun1(t, g, t.TempDir(), "ls-remote", url)
	if err := os.RemoveAll(copyOf(copies)); err != nil {
		t.Fatal(err)
	}

	// When a runner clones the repo from the gateway
	clone := filepath.Join(t.TempDir(), "clone")
	gitAsRun1(t, g, t.TempDir(), "clone", "--quiet", url, clone)

	// Then the copy is there again with GitHub's main
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "rev-parse", "refs/heads/main")); got != main {
		t.Errorf("copy's main = %s, want %s", got, main)
	}
}

func TestUpdate_GivesNoAccessNamingTheRepoWhenGitHubRefusesTheKey(t *testing.T) {
	t.Parallel()

	// Given a GitHub that wants another key than the gateway's
	gh, _ := newGitHub(t)
	server := gh.serve(t, "the right key")
	g := newGateway(t, gateway.CopiesConfig{URL: func(r string) string { return server.URL + "/" + r + ".git" }, Token: staticTokenSource("a wrong key")})

	// When the gateway brings its copy up to date
	err := g.Update(t.Context(), repo)

	// Then the error is the gateway's no-access error, naming the repo
	var noAccess *gateway.NoAccessError
	if !errors.As(err, &noAccess) {
		t.Fatalf("Update() = %v, want a *gateway.NoAccessError", err)
	}
	if !strings.Contains(err.Error(), "no access to "+repo) {
		t.Errorf("error = %q, want it to name %s", err, repo)
	}
}

func TestUpdate_SendsTheKeyWithoutWritingItIntoTheCopy(t *testing.T) {
	t.Parallel()

	// Given a GitHub that wants the gateway's key
	const key = "the-right-key"
	gh, _ := newGitHub(t)
	server := gh.serve(t, key)
	copies := t.TempDir()
	g := newGateway(t, gateway.CopiesConfig{
		Dir: copies, URL: func(r string) string { return server.URL + "/" + r + ".git" }, Token: staticTokenSource(key),
	})

	// When the gateway makes its copy and brings it up to date
	for range 2 {
		if err := g.Update(t.Context(), repo); err != nil {
			t.Fatalf("Update() = %v", err)
		}
	}

	// Then the copy's config holds neither the key nor an extra header
	config, err := os.ReadFile(filepath.Join(copyOf(copies), "config"))
	if err != nil {
		t.Fatal(err)
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + key))
	for _, secret := range []string{key, basic, "extraheader"} {
		if strings.Contains(strings.ToLower(string(config)), strings.ToLower(secret)) {
			t.Errorf("the copy's config holds %q:\n%s", secret, config)
		}
	}
}

func TestDefaultBranch_IsTheBranchGitHubsHEADPointsAt(t *testing.T) {
	t.Parallel()

	// Given a GitHub whose HEAD points at trunk
	gh, work := newGitHub(t)
	gitIn(t, work, "push", "--quiet", "origin", "main:trunk")
	gitIn(t, gh.path(repo), "symbolic-ref", "HEAD", "refs/heads/trunk")
	g, _, _ := localGateway(t, gh, gateway.CopiesConfig{})

	// When the gateway reads the default branch, with no copy yet
	got, err := g.DefaultBranch(t.Context(), repo)

	// Then it is trunk
	if err != nil || got != "trunk" {
		t.Errorf("DefaultBranch() = %q, %v, want trunk", got, err)
	}
}

func TestHandler_FetchIsAnsweredWithARetryableErrorWhenGitHubIsGone(t *testing.T) {
	t.Parallel()

	// Given a gateway whose GitHub no longer answers
	gh, _ := newGitHub(t)
	server := gh.serve(t, "key")
	g := newGateway(t, gateway.CopiesConfig{URL: func(r string) string { return server.URL + "/" + r + ".git" }, Token: staticTokenSource("key")})
	if err := g.Update(t.Context(), repo); err != nil {
		t.Fatalf("Update() = %v", err)
	}
	server.Close()
	front := newServer(t, g)
	grantRun(t, g, 1)

	// When the gateway brings its copy up to date, and a runner fetches through it
	err := g.Update(t.Context(), repo)
	out, fetchErr := gitTry(t, t.TempDir(), append(asRun(g, 1), "ls-remote", front+"/"+repo+".git")...)

	// Then the update gives the retryable error, and the fetch is answered 503
	var unreachable *gateway.UnreachableError
	if !errors.As(err, &unreachable) {
		t.Errorf("Update() = %v, want a *gateway.UnreachableError", err)
	}
	if fetchErr == nil || !strings.Contains(out, "503") {
		t.Errorf("ls-remote = %v\n%s, want it answered 503", fetchErr, out)
	}
}

func TestHandler_AnswersNotFoundForARepoItDoesNotServe(t *testing.T) {
	t.Parallel()

	// Given a gateway serving only acme/widget to run 1, and a repo GitHub also has, with a copy of it already there
	gh, work := newGitHub(t)
	other := "acme/private"
	if err := os.MkdirAll(gh.path(other), 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, gh.path(other), "init", "--quiet", "--bare", "--initial-branch=main")
	gitIn(t, work, "push", "--quiet", gh.path(other), "main")
	g, copies, url := localGateway(t, gh, gateway.CopiesConfig{})
	grantRun(t, g, 1)
	gitIn(t, copies, "clone", "--quiet", "--bare", gh.path(other), filepath.Join(copies, other+".git"))
	otherURL := strings.TrimSuffix(url, repo+".git") + other + ".git"

	// When run 1 fetches the other repo, and asks for a pack of it
	_, lsErr := gitTry(t, t.TempDir(), append(asRun(g, 1), "ls-remote", otherURL)...)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, otherURL+"/git-upload-pack", strings.NewReader("0000"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", g.RunAuthorization(1))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Then both are refused, the pack with 404
	if lsErr == nil {
		t.Error("ls-remote of the other repo succeeded, want it refused")
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("upload-pack status = %d, want 404", resp.StatusCode)
	}
}

func TestUpdate_PointsTheCopysHEADAtGitHubsNewDefaultBranch(t *testing.T) {
	t.Parallel()

	// Given a copy made while GitHub's HEAD was main, after which GitHub's default branch became trunk and main went
	gh, work := newGitHub(t)
	g, copies, _ := localGateway(t, gh, gateway.CopiesConfig{})
	if err := g.Update(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "push", "--quiet", "origin", "main:trunk")
	gitIn(t, gh.path(repo), "symbolic-ref", "HEAD", "refs/heads/trunk")
	gitIn(t, work, "push", "--quiet", "origin", ":main")

	// When the copy is brought up to date
	err := g.Update(t.Context(), repo)
	// Then its HEAD points at trunk
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(gitIn(t, copyOf(copies), "symbolic-ref", "HEAD")); got != "refs/heads/trunk" {
		t.Errorf("copy's HEAD = %s, want refs/heads/trunk", got)
	}
}
