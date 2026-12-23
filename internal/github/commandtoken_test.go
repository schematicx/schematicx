package github_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/schematicx/schematicx/internal/github"
)

// countingTokenScript writes a script that appends a line to count at each run, writes its argument count and
// arguments to count.args, and prints "<prefix>-<run number>".
func countingTokenScript(t *testing.T, prefix string) (script, count string) {
	t.Helper()
	dir := t.TempDir()
	script, count = filepath.Join(dir, "mint-token"), filepath.Join(dir, "count")
	body := "#!/bin/sh\n" +
		"echo run >> '" + count + "'\n" +
		"{ echo \"$#\"; for a in \"$@\"; do echo \"$a\"; done; } > '" + count + ".args'\n" +
		"echo \"" + prefix + "-$(wc -l < '" + count + "' | tr -d ' ')\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, count
}

func runsOf(t *testing.T, count string) int {
	t.Helper()
	raw, err := os.ReadFile(count)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "\n")
}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func TestCommandToken_RunsTheCommandOnceForTwoCallsWithinFiftyMinutes(t *testing.T) {
	// Given a CommandToken whose script counts its runs, on a fake clock
	script, count := countingTokenScript(t, "tok")
	clock := &fakeClock{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	source := &github.CommandToken{Argv: []string{script}, Now: clock.Now}

	// When asking for the token, and again 49 minutes later
	first, err := source.Token(t.Context())
	if err != nil {
		t.Fatalf("first Token: %v", err)
	}
	clock.now = clock.now.Add(49 * time.Minute)
	second, err := source.Token(t.Context())
	if err != nil {
		t.Fatalf("second Token: %v", err)
	}

	// Then the script ran once and both calls gave its token
	if runs := runsOf(t, count); runs != 1 {
		t.Errorf("runs = %d, want 1", runs)
	}
	if first != "tok-1" || second != "tok-1" {
		t.Errorf("tokens = %q, %q; want tok-1 twice", first, second)
	}
}

func TestCommandToken_RunsTheCommandAgainAfterFiftyMinutes(t *testing.T) {
	// Given a CommandToken that has fetched its token once, on a fake clock
	script, count := countingTokenScript(t, "tok")
	clock := &fakeClock{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	source := &github.CommandToken{Argv: []string{script}, Now: clock.Now}
	if _, err := source.Token(t.Context()); err != nil {
		t.Fatalf("first Token: %v", err)
	}

	// When asking again 50 minutes later
	clock.now = clock.now.Add(50 * time.Minute)
	token, err := source.Token(t.Context())
	// Then the script ran again and its new token is given
	if err != nil {
		t.Fatalf("second Token: %v", err)
	}
	if runs := runsOf(t, count); runs != 2 || token != "tok-2" {
		t.Errorf("runs = %d, token %q; want 2 and tok-2", runs, token)
	}
}

func TestCommandToken_KeepsANewerTokenWhenAnOlderOneIsForgotten(t *testing.T) {
	// Given a CommandToken that fetched tok-1, forgot it after a 401 and fetched tok-2
	script, count := countingTokenScript(t, "tok")
	source := &github.CommandToken{Argv: []string{script}}
	if _, err := source.Token(t.Context()); err != nil {
		t.Fatalf("first Token: %v", err)
	}
	source.Forget("tok-1")
	if _, err := source.Token(t.Context()); err != nil {
		t.Fatalf("second Token: %v", err)
	}

	// When a late 401 for a request sent with tok-1 forgets tok-1 again
	source.Forget("tok-1")
	token, err := source.Token(t.Context())
	// Then tok-2 is still given and the script did not run a third time
	if err != nil {
		t.Fatalf("third Token: %v", err)
	}
	if runs := runsOf(t, count); runs != 2 || token != "tok-2" {
		t.Errorf("runs = %d, token %q; want 2 and tok-2", runs, token)
	}
}

func TestCommandToken_PassesShellTextAsOneLiteralArgument(t *testing.T) {
	// Given a CommandToken whose argument holds shell syntax
	script, count := countingTokenScript(t, "tok")
	source := &github.CommandToken{Argv: []string{script, "$HOME; echo x"}}

	// When asking for the token
	if _, err := source.Token(t.Context()); err != nil {
		t.Fatalf("Token: %v", err)
	}

	// Then the script got exactly one argument, the text as written
	raw, err := os.ReadFile(count + ".args")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff("1\n$HOME; echo x\n", string(raw)); diff != "" {
		t.Errorf("arguments (-want +got):\n%s", diff)
	}
}

func TestCommandToken_RefusesEmptyOutput(t *testing.T) {
	// Given a command that prints only space
	script := filepath.Join(t.TempDir(), "mint-token")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '  '\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := &github.CommandToken{Argv: []string{script}}

	// When asking for the token
	_, err := source.Token(t.Context())

	// Then it fails naming the command
	if err == nil || !strings.Contains(err.Error(), script) {
		t.Errorf("err = %v, want one naming %s", err, script)
	}
}

func TestCommandToken_AFailedRunNamesTheCommandAndStatusWithoutItsOutput(t *testing.T) {
	// Given a command that prints a token to stdout and to stderr, and exits 3
	script := filepath.Join(t.TempDir(), "mint-token")
	body := "#!/bin/sh\necho stdout-token-5f2a91\necho 'minted stderr-token-8c3d07, then failed' >&2\nexit 3\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	source := &github.CommandToken{Argv: []string{script}}

	// When asking for the token
	_, err := source.Token(t.Context())

	// Then the error names the command and its status, and holds neither stdout nor stderr
	if err == nil {
		t.Fatal("Token succeeded, want an error")
	}
	for _, want := range []string{script, "exit status 3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
	}
	for _, token := range []string{"stdout-token-5f2a91", "stderr-token-8c3d07"} {
		if strings.Contains(err.Error(), token) {
			t.Errorf("err = %q, holds the command's output %q", err, token)
		}
	}
}

// unauthorizedGitHub answers the first refuse requests 401 and the rest as a created comment, recording each
// request's Authorization header and body.
type unauthorizedGitHub struct {
	refuse int

	mu     sync.Mutex
	auths  []string
	bodies []string
}

func (g *unauthorizedGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.auths = append(g.auths, r.Header.Get("Authorization"))
	g.bodies = append(g.bodies, string(body))
	refused := len(g.auths) <= g.refuse
	g.mu.Unlock()
	if refused {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(`{"id":1}`))
}

func TestClient_FetchesTheCommandTokenAgainAndResendsAfterA401(t *testing.T) {
	// Given a client with a CommandToken against a GitHub that refuses the first request
	script, count := countingTokenScript(t, "ghs-retry-token")
	gh := &unauthorizedGitHub{refuse: 1}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: &github.CommandToken{Argv: []string{script}}}

	// When posting a comment
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")
	// Then the command ran twice and the call succeeded, resending the same body with the new token
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if runs := runsOf(t, count); runs != 2 {
		t.Errorf("runs = %d, want 2", runs)
	}
	if diff := cmp.Diff([]string{"Bearer ghs-retry-token-1", "Bearer ghs-retry-token-2"}, gh.auths); diff != "" {
		t.Errorf("auths (-want +got):\n%s", diff)
	}
	if len(gh.bodies) != 2 || gh.bodies[1] != gh.bodies[0] || !strings.Contains(gh.bodies[1], "Looks good") {
		t.Errorf("bodies = %q, want the comment sent twice alike", gh.bodies)
	}
}

func TestClient_FailsUnauthorizedAfterExactlyTwoRequestsWhenBothAre401(t *testing.T) {
	// Given a client with a CommandToken against a GitHub that refuses every request, and a debug-level logger
	script, _ := countingTokenScript(t, "ghs-refused-token")
	gh := &unauthorizedGitHub{refuse: 1 << 30}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: &github.CommandToken{Argv: []string{script}}}

	// When posting a comment, logging its error as a caller would
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")
	logger.Debug("comment failed", "err", err)

	// Then it is an *UnauthorizedError after two requests, and neither it nor the log holds a token
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Fatalf("err = %v, want an *UnauthorizedError", err)
	}
	if len(gh.auths) != 2 {
		t.Errorf("requests = %d, want 2", len(gh.auths))
	}
	for _, token := range []string{"ghs-refused-token-1", "ghs-refused-token-2"} {
		if strings.Contains(err.Error(), token) || strings.Contains(logs.String(), token) {
			t.Errorf("err %q or log %q holds %s", err, logs.String(), token)
		}
	}
}

func TestClient_SendsTheNextCallWithANewTokenAfterBothTokensOfACallAre401(t *testing.T) {
	// Given a client with a CommandToken whose first call was refused with both its tokens, against a GitHub that then
	// creates comments
	script, _ := countingTokenScript(t, "ghs-token")
	gh := &unauthorizedGitHub{refuse: 2}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: &github.CommandToken{Argv: []string{script}}}
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err == nil {
		t.Fatal("first CreateComment succeeded, want it refused")
	}

	// When posting another comment
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Still good")
	// Then it is sent once, with a third token, and not with the refused second one
	if err != nil {
		t.Fatalf("second CreateComment: %v", err)
	}
	want := []string{"Bearer ghs-token-1", "Bearer ghs-token-2", "Bearer ghs-token-3"}
	if diff := cmp.Diff(want, gh.auths); diff != "" {
		t.Errorf("auths (-want +got):\n%s", diff)
	}
}

func TestClient_SendsOnceAfterA401WhenTheSourceKeepsNoToken(t *testing.T) {
	// Given a client with an EnvToken against a GitHub that refuses the first request
	gh := &unauthorizedGitHub{refuse: 1}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: github.EnvToken{
		Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: lookupFrom(map[string]string{"ALTAIR_GITHUB_TOKEN": "altair-token"}),
	}}

	// When posting a comment
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")

	// Then it fails unauthorized after the one request
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) || len(gh.auths) != 1 {
		t.Errorf("err = %v after %d requests, want an *UnauthorizedError after 1", err, len(gh.auths))
	}
}

// rotatingAccountsClient is a client whose token_command gives tok-1 of app-a and, at each refetch 50 minutes on by
// the returned clock, tok-2 of app-b and then tok-3 of app-a again, against a GitHub that answers each token's viewer
// and creates any comment.
func rotatingAccountsClient(t *testing.T) (*github.Client, *fakeClock) {
	t.Helper()
	script, _ := countingTokenScript(t, "tok")
	clock := &fakeClock{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	logins := map[string]string{"Bearer tok-1": "app-a", "Bearer tok-2": "app-b", "Bearer tok-3": "app-a"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+logins[r.Header.Get("Authorization")]+`"}}}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":1}`)
	}))
	t.Cleanup(server.Close)
	tokens := &github.CommandToken{Argv: []string{script}, Now: clock.Now}
	return &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: tokens}, clock
}

func TestClient_ReadsTheLoginAgainAfterTheCommandTokenChangesAccounts(t *testing.T) {
	// Given a client whose token_command gives tok-1 of app-a and, once refetched, tok-2 of app-b, that has read app-a
	client, clock := rotatingAccountsClient(t)
	if login, err := client.Login(t.Context()); err != nil || login != "app-a" {
		t.Fatalf("first Login = %q, %v; want app-a", login, err)
	}

	// When a comment is posted 50 minutes later, with the refetched tok-2, and the login is asked for again
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	login, err := client.Login(t.Context())

	// Then the login is app-b's, the account the token now in use belongs to
	if err != nil || login != "app-b" {
		t.Errorf("Login = %q, %v; want app-b", login, err)
	}
}

func TestTrust_ExcludesBothAccountsOfAnIdentityWhoseTokenChangedAccounts(t *testing.T) {
	// Given trust listing app-a and app-b, with an identity whose client read app-a and then sent app-b's tok-2
	client, clock := rotatingAccountsClient(t)
	trust := github.NewTrust("factory-bot", []string{"app-a", "app-b"}).WithIdentities(client)
	if may := trust.Resolved(t.Context()).MayStart("app-a"); may {
		t.Fatal("app-a may start before the change, want it excluded as the identity")
	}
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}

	// When resolving trust again
	resolved := trust.Resolved(t.Context())

	// Then neither account may start work or approve, the earlier one included
	for _, login := range []string{"app-a", "app-b"} {
		if resolved.MayStart(login) {
			t.Errorf("MayStart(%q) = true, want false for an account the identity has had", login)
		}
	}
}

func TestTrust_ExcludesTheAccountAnIdentitysRefetchedTokenHasBeforeItPostsWithIt(t *testing.T) {
	// Given trust listing app-b, with an identity whose client read app-a and whose token is refetchable as app-b's
	client, clock := rotatingAccountsClient(t)
	trust := github.NewTrust("factory-bot", []string{"app-b"}).WithIdentities(client)
	_ = trust.Resolved(t.Context())
	clock.now = clock.now.Add(50 * time.Minute)

	// When resolving trust again, with nothing posted since
	resolved := trust.Resolved(t.Context())

	// Then app-b, the account the identity's token now belongs to, may not start work or approve
	if resolved.MayStart("app-b") {
		t.Error(`MayStart("app-b") = true, want false for the account the identity's token now has`)
	}
}

func TestTrust_ResolvedExcludesAnAccountTheIdentityPostsWithAfterTheResolve(t *testing.T) {
	// Given trust listing app-b, resolved while the identity's client had read only app-a
	client, clock := rotatingAccountsClient(t)
	trust := github.NewTrust("factory-bot", []string{"app-b"}).WithIdentities(client)
	resolved := trust.Resolved(t.Context())

	// When the identity then posts with its refetched tok-2, app-b's
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}

	// Then the earlier resolved trust no longer lets app-b start work or approve
	if resolved.MayStart("app-b") {
		t.Error(`MayStart("app-b") = true, want false once the identity posted as app-b`)
	}
}

func TestTrust_ExcludesAnAccountTheIdentityOnlyPostedWithBetweenTwoLoginReads(t *testing.T) {
	// Given trust listing app-b, with an identity that read app-a, posted with app-b's tok-2 and then got app-a's tok-3
	client, clock := rotatingAccountsClient(t)
	trust := github.NewTrust("factory-bot", []string{"app-b"}).WithIdentities(client)
	_ = trust.Resolved(t.Context())
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Still good"); err != nil {
		t.Fatalf("second CreateComment: %v", err)
	}

	// When resolving trust
	resolved := trust.Resolved(t.Context())

	// Then app-b, whose token the identity posted with, may not start work or approve
	if resolved.MayStart("app-b") {
		t.Error(`MayStart("app-b") = true, want false for the account the identity posted with`)
	}
}

func TestClient_RefusesToSendWithANewTokenWhoseLoginCannotBeRead(t *testing.T) {
	// Given a client that read its login with tok-1, whose GitHub cannot answer the viewer of tok-2
	script, _ := countingTokenScript(t, "tok")
	clock := &fakeClock{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	var mu sync.Mutex
	var comments int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				_, _ = io.WriteString(w, `{"errors":[{"message":"Something went wrong"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"app-a"}}}`)
			return
		}
		mu.Lock()
		comments++
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":1}`)
	}))
	t.Cleanup(server.Close)
	tokens := &github.CommandToken{Argv: []string{script}, Now: clock.Now}
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: tokens}
	if login, err := client.Login(t.Context()); err != nil || login != "app-a" {
		t.Fatalf("Login = %q, %v; want app-a", login, err)
	}

	// When posting a comment 50 minutes later, with the refetched tok-2
	clock.now = clock.now.Add(50 * time.Minute)
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")

	// Then the call fails and no comment reached GitHub
	mu.Lock()
	defer mu.Unlock()
	if err == nil || comments != 0 {
		t.Errorf("CreateComment = %v with %d comments sent, want an error and none", err, comments)
	}
}

// viewerGitHub answers the viewer of each token in viewers with its login, or 401 when that is "", and creates any
// comment, recording each request's Authorization header and each comment's.
type viewerGitHub struct {
	viewers map[string]string

	mu       sync.Mutex
	requests []string
	comments []string
}

func (g *viewerGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	g.mu.Lock()
	g.requests = append(g.requests, auth)
	if r.URL.Path != "/graphql" {
		g.comments = append(g.comments, auth)
	}
	g.mu.Unlock()
	if r.URL.Path != "/graphql" {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":1}`)
		return
	}
	login := g.viewers[auth]
	if login == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
		return
	}
	_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+login+`"}}}`)
}

// primedViewerClient is a client on a fake clock whose token_command gives tok-1, tok-2, … at each fetch, that has read
// tok-1's login and is 50 minutes on, so its next request fetches tok-2.
func primedViewerClient(t *testing.T, gh *viewerGitHub) *github.Client {
	t.Helper()
	script, _ := countingTokenScript(t, "tok")
	clock := &fakeClock{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	tokens := &github.CommandToken{Argv: []string{script}, Now: clock.Now}
	client := &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: tokens}
	if login, err := client.Login(t.Context()); err != nil || login != gh.viewers["Bearer tok-1"] {
		t.Fatalf("Login = %q, %v; want %s", login, err, gh.viewers["Bearer tok-1"])
	}
	clock.now = clock.now.Add(50 * time.Minute)
	gh.mu.Lock()
	gh.requests = nil
	gh.mu.Unlock()
	return client
}

func TestClient_PostsWithTheTokenWhoseLoginWasReadAfterTheNewTokensViewerIs401(t *testing.T) {
	// Given a primed client whose new tok-2 GitHub refuses, and whose refetched tok-3 is app-c's
	gh := &viewerGitHub{viewers: map[string]string{"Bearer tok-1": "app-a", "Bearer tok-3": "app-c"}}
	client := primedViewerClient(t, gh)

	// When posting a comment
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")
	// Then the comment is posted once, with tok-3, the token whose login was read
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if diff := cmp.Diff([]string{"Bearer tok-3"}, gh.comments); diff != "" {
		t.Errorf("comment Authorization headers (-want +got):\n%s", diff)
	}
}

func TestClient_StopsAfterTwoRequestsWhenTheNewTokensViewerIs401Twice(t *testing.T) {
	// Given a primed client whose new tok-2 and refetched tok-3 GitHub both refuse
	gh := &viewerGitHub{viewers: map[string]string{"Bearer tok-1": "app-a"}}
	client := primedViewerClient(t, gh)

	// When posting a comment
	err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good")

	// Then it fails unauthorized after the two viewer reads, and no comment is sent
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Errorf("err = %v, want an *UnauthorizedError", err)
	}
	if diff := cmp.Diff([]string{"Bearer tok-2", "Bearer tok-3"}, gh.requests); diff != "" {
		t.Errorf("requests' Authorization headers (-want +got):\n%s", diff)
	}
}

func TestTrust_ExcludesTheAccountAnIdentityFirstPostedWithBeforeItsLoginWasRead(t *testing.T) {
	// Given trust listing app-a, with an identity client that verifies logins and has read none yet
	client, clock := rotatingAccountsClient(t)
	client.VerifyLogins = true
	trust := github.NewTrust("factory-bot", []string{"app-a"}).WithIdentities(client)

	// When it posts with app-a's tok-1, and trust is resolved once its token_command gives app-b's tok-2
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Looks good"); err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	clock.now = clock.now.Add(50 * time.Minute)
	if err := client.CreateComment(t.Context(), "acme/widgets", 12, "Still good"); err != nil {
		t.Fatalf("second CreateComment: %v", err)
	}
	resolved := trust.Resolved(t.Context())

	// Then app-a, the account of its first post, may not start work or approve
	if resolved.MayStart("app-a") {
		t.Error(`MayStart("app-a") = true, want false for the account the identity first posted with`)
	}
}
