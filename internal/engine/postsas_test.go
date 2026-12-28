package engine_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/engine/fakeclaude"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
)

type authRequest struct {
	Method, Path, Auth string
}

// authGitHub is a fake GitHub that records each request with its Authorization header. It answers PR #12 as open and
// a comment on #12 as created, and leaves the rest to pullsGitHub.
type authGitHub struct {
	pulls pullsGitHub
	// refuseComments is how many comment posts are answered 401 before one is created.
	refuseComments int

	mu       sync.Mutex
	requests []authRequest
}

func (g *authGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, authRequest{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization")})
	refuse := r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/12/comments" &&
		g.refuseComments > 0
	if refuse {
		g.refuseComments--
	}
	g.mu.Unlock()
	switch {
	case refuse:
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/widgets/pulls/12":
		(&commentPRGitHub{state: "open"}).ServeHTTP(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/12/comments":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	default:
		g.pulls.ServeHTTP(w, r)
	}
}

// authOf is the Authorization header of each request to method and path, in order.
func (g *authGitHub) authOf(method, path string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var auths []string
	for _, r := range g.requests {
		if r.Method == method && r.Path == path {
			auths = append(auths, r.Auth)
		}
	}
	return auths
}

// postsAsFixture is a fixture whose implement station lists comment_pr and posts as postsAs, reading gh
// with main-token, with an identity altair reading gh with the token in ALTAIR_GITHUB_TOKEN.
func postsAsFixture(t *testing.T, gh *authGitHub, postsAs string) fixture {
	t.Helper()
	t.Setenv("ALTAIR_GITHUB_TOKEN", "altair-token")
	f := newFixture(t, "")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "comment_pr"})
	station.PostsAs = postsAs
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Pulls = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("main-token")}
	f.engine.Posters = map[string]engine.Identity{"altair": &github.Client{
		BaseURL: server.URL, HTTP: server.Client(),
		Tokens: github.EnvToken{Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: os.LookupEnv},
	}}
	return f
}

func TestCommentPR_PostsWithTheTokenOfTheIdentityTheStationPostsAs(t *testing.T) {
	// Given a station posting as altair whose claude commits, opens the PR and then comments on it
	gh := &authGitHub{}
	f := postsAsFixture(t, gh, "altair")
	station := &f.engine.Definition.Current().Factories[0].Stations[0]
	station.Tools = append(station.Tools, factory.Tool{Name: "open_pr"})
	dir := t.TempDir()
	head, prOut, commentOut := filepath.Join(dir, "head"), filepath.Join(dir, "pr"), filepath.Join(dir, "comment")
	fakeClaudeStream(t, f.engine, "success.jsonl", commitScript(head)+"\ntool open_pr '{}' '"+prOut+"'\n"+
		"tool comment_pr '"+textArgs(t, "@coderabbitai review")+"' '"+commentOut+"'\n"+
		"finish '{\"summary\":\"Opened the PR.\",\"short\":\"pr opened\"}' '"+filepath.Join(dir, "finish")+"'")

	// When the engine runs once
	if err := f.engine.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the comment is posted with altair's token, while opening and reading the PR use the main token
	if answer := readToolAnswer(t, commentOut); answer.IsError {
		t.Fatalf("comment_pr answer = %+v, want it accepted", answer)
	}
	if diff := cmp.Diff([]string{"Bearer altair-token"},
		gh.authOf(http.MethodPost, "/repos/acme/widgets/issues/12/comments")); diff != "" {
		t.Errorf("comment auth (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"Bearer main-token"}, gh.authOf(http.MethodPost, "/repos/acme/widgets/pulls")); diff != "" {
		t.Errorf("open auth (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"Bearer main-token"}, gh.authOf(http.MethodGet, "/repos/acme/widgets/pulls/12")); diff != "" {
		t.Errorf("read auth (-want +got):\n%s", diff)
	}
}

func TestCommentPR_PostsWithTheMainTokenWhenTheStationPostsAsNobody(t *testing.T) {
	// Given a station without posts_as whose work item's PR #12 is open, while an identity altair is set up
	gh := &authGitHub{}
	f := postsAsFixture(t, gh, "")
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then the comment is posted with the main token
	if answer.IsError {
		t.Fatalf("comment_pr answer = %+v, want it accepted", answer)
	}
	if diff := cmp.Diff([]string{"Bearer main-token"},
		gh.authOf(http.MethodPost, "/repos/acme/widgets/issues/12/comments")); diff != "" {
		t.Errorf("comment auth (-want +got):\n%s", diff)
	}
}

func TestCommentPR_RefusesWhenTheIdentityTheStationPostsAsIsNotSetUp(t *testing.T) {
	// Given a station posting as vega, an identity that is not set up, whose work item's PR #12 is open
	gh := &authGitHub{}
	f := postsAsFixture(t, gh, "vega")
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then it is refused naming vega and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "vega") {
		t.Errorf("answer = %+v, want a refusal naming vega", answer)
	}
	if got := gh.authOf(http.MethodPost, "/repos/acme/widgets/issues/12/comments"); len(got) != 0 {
		t.Errorf("comments posted with %q, want none", got)
	}
}

func TestCommentPR_KeepsATokenCommandsTokensOutOfTheHistoryAndLog(t *testing.T) {
	// Given a station posting as altair, whose token_command prints a new token at each run, a GitHub that refuses the
	// first comment, and an engine logging at debug level
	gh := &authGitHub{refuseComments: 1}
	f := postsAsFixture(t, gh, "altair")
	dir := t.TempDir()
	script, count := filepath.Join(dir, "mint-token"), filepath.Join(dir, "count")
	body := "#!/bin/sh\necho run >> '" + count + "'\necho \"ghs-altair-7c41-$(wc -l < '" + count + "' | tr -d ' ')\"\n"
	fakeclaude.WriteExecutable(t, script, body)
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.engine.Posters["altair"] = &github.Client{
		BaseURL: server.URL, HTTP: server.Client(), Tokens: &github.CommandToken{Argv: []string{script}},
	}
	var logs bytes.Buffer
	f.engine.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then the comment is posted with the second token, and no token is in the answer, the history or the log
	if answer.IsError {
		t.Fatalf("comment_pr answer = %+v, want it accepted", answer)
	}
	if diff := cmp.Diff([]string{"Bearer ghs-altair-7c41-1", "Bearer ghs-altair-7c41-2"},
		gh.authOf(http.MethodPost, "/repos/acme/widgets/issues/12/comments")); diff != "" {
		t.Errorf("comment auth (-want +got):\n%s", diff)
	}
	history, err := f.store.WorkItemHistory(t.Context(), "G", 1)
	if err != nil {
		t.Fatal(err)
	}
	recorded := fmt.Sprintf("%+v %+v %+v", answer, history, detail(t, f.store))
	if !strings.Contains(recorded, "@coderabbitai review") {
		t.Errorf("history = %s, want it to hold the comment", recorded)
	}
	if strings.Contains(recorded, "ghs-altair-7c41") || strings.Contains(logs.String(), "ghs-altair-7c41") {
		t.Errorf("a token reached the history %s or the log %s", recorded, logs.String())
	}
}

func TestCommentPR_RefusesToPostAsAnIdentityBeforeTheIdentitiesLoginsAreChecked(t *testing.T) {
	// Given a station posting as altair whose PR #12 is open, while the identities' logins are not yet checked
	gh := &authGitHub{}
	f := postsAsFixture(t, gh, "altair")
	f.engine.PostersChecked = func() bool { return false }
	setPR(t, f, 12)

	// When the agent calls comment_pr
	answer := commentPRRun(t, f, textArgs(t, "@coderabbitai review"))

	// Then it is refused naming altair and nothing is posted
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "altair") {
		t.Errorf("answer = %+v, want a refusal naming altair", answer)
	}
	if got := gh.authOf(http.MethodPost, "/repos/acme/widgets/issues/12/comments"); len(got) != 0 {
		t.Errorf("comments posted with %q, want none", got)
	}
}
