package gateway_test

import (
	"context"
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

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
)

var (
	_ github.Logins = (*github.Client)(nil)
	_ github.Logins = (*gateway.Client)(nil)
)

// loginStandIn is a GitHub whose viewer is the login logins gives the request's token, and which answers 401 to any
// other token, echoing it in the body and a header. It keeps the token of each comment posted on acme/widgets#5, and
// counts every request.
type loginStandIn struct {
	*httptest.Server
	mu        sync.Mutex
	logins    map[string]string
	commented []string
	requests  int
}

func newLoginStandIn(t *testing.T, logins map[string]string) *loginStandIn {
	t.Helper()
	s := &loginStandIn{logins: logins}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		s.mu.Lock()
		s.requests++
		login, ok := s.logins[token]
		s.mu.Unlock()
		if !ok {
			w.Header().Set("X-Echo", "Bearer "+token)
			http.Error(w, `{"message":"Bad credentials for `+token+`"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/graphql":
			_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"`+login+`"}}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/widgets/issues/5/comments":
			s.mu.Lock()
			s.commented = append(s.commented, token)
			s.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":11}`)
		case r.URL.Path == "/repos/acme/widgets":
			_, _ = io.WriteString(w, `{"default_branch":"main"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *loginStandIn) commentTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commented...)
}

func (s *loginStandIn) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// tokenCommand is a token_command printing token.
func tokenCommand(t *testing.T, token string) []string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho "+token+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return []string{script}
}

// switchableToken is a main token a test may change.
type switchableToken struct {
	mu    sync.Mutex
	token string
}

func (s *switchableToken) set(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

func (s *switchableToken) Token(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token, nil
}

// requestRecorder sends with next and keeps every request's headers and body as text.
type requestRecorder struct {
	next     http.RoundTripper
	requests safeBuffer
}

func (r *requestRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	_ = req.Header.Write(&r.requests)
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		_, _ = r.requests.Write(body)
		req.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	return r.next.RoundTrip(req)
}

// identityGateway serves a gateway made by gateway.New for standIn, with main as the main token and identities, logging
// to logs, and returns a client of it.
func identityGateway(t *testing.T, standIn *httptest.Server, main github.TokenSource,
	identities map[string]config.Identity, logs io.Writer,
) *gateway.Client {
	t.Helper()
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: main}, gateway.Settings{Identities: identities}, noCopies(t),
		slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return engineClient(t, server)
}

func TestGateway_PostsAsANamedIdentityWithItsTokenAndTheRequestHoldsOnlyItsName(t *testing.T) {
	for _, tc := range []struct {
		name     string
		identity func(t *testing.T) config.Identity
	}{
		{name: "token_env", identity: func(t *testing.T) config.Identity {
			t.Setenv("ALTAIR_GITHUB_TOKEN", "ghp_altair_secret")
			return config.Identity{TokenEnv: "ALTAIR_GITHUB_TOKEN"}
		}},
		{name: "token_command", identity: func(t *testing.T) config.Identity {
			return config.Identity{TokenCommand: tokenCommand(t, "ghp_altair_secret")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway holding the main token and identity altair's from its tc.name, and a client recording
			// its requests to the gateway
			standIn := newLoginStandIn(t, map[string]string{"ghp_main_secret": "factory-bot", "ghp_altair_secret": "altair-bot"})
			client := identityGateway(t, standIn.Server, staticTokenSource("ghp_main_secret"),
				map[string]config.Identity{"altair": tc.identity(t)}, io.Discard)
			var sent requestRecorder
			client = gateway.Through(client, func(jobs http.RoundTripper) http.RoundTripper {
				sent.next = jobs
				return &sent
			})

			// When posting a comment as altair
			err := client.As("altair").CreateComment(t.Context(), "acme/widgets", 5, "Looks good")

			// Then GitHub got the comment with altair's token, and the request to the gateway named altair and held
			// no token
			if diff := cmp.Diff([]string{"ghp_altair_secret"}, standIn.commentTokens()); err != nil || diff != "" {
				t.Errorf("CreateComment = %v; comment tokens (-want +got):\n%s", err, diff)
			}
			requests := sent.requests.String()
			if !strings.Contains(requests, "Schematicx-Identity: altair") {
				t.Errorf("requests to the gateway %q do not name altair", requests)
			}
			for _, token := range []string{"ghp_altair_secret", "ghp_main_secret"} {
				if strings.Contains(requests, token) {
					t.Errorf("requests to the gateway %q hold %s", requests, token)
				}
			}
		})
	}
}

func TestGateway_RefusesAnUnknownIdentityBeforeReachingGitHub(t *testing.T) {
	// Given a gateway holding the main token and identity altair's
	t.Setenv("ALTAIR_GITHUB_TOKEN", "ghp_altair_secret")
	standIn := newLoginStandIn(t, map[string]string{"ghp_main_secret": "factory-bot", "ghp_altair_secret": "altair-bot"})
	client := identityGateway(t, standIn.Server, staticTokenSource("ghp_main_secret"),
		map[string]config.Identity{"altair": {TokenEnv: "ALTAIR_GITHUB_TOKEN"}}, io.Discard)

	// When posting a comment as vega
	err := client.As("vega").CreateComment(t.Context(), "acme/widgets", 5, "Looks good")

	// Then the gateway refuses vega as an unknown identity, and GitHub is never asked
	var unknown *gateway.UnknownIdentityError
	if !errors.As(err, &unknown) || unknown.Name != "vega" {
		t.Errorf("CreateComment = %v, want *gateway.UnknownIdentityError for vega", err)
	}
	if n := standIn.requestCount(); n != 0 {
		t.Errorf("GitHub got %d requests, want none", n)
	}
}

// loginRead is what a login read answers: the login and the kind of its error.
type loginRead struct {
	Login   string
	Changed *github.AccountChangedError
	Refused bool
	Failed  bool
}

func loginReadOf(login string, err error) loginRead {
	read := loginRead{Login: login, Failed: err != nil}
	var unauthorized *github.UnauthorizedError
	read.Refused = errors.As(err, &unauthorized)
	_ = errors.As(err, &read.Changed)
	if read.Refused || read.Changed != nil {
		read.Failed = false
	}
	return read
}

func TestGateway_AnswersLoginReadsAsGitHubDoesDirectly(t *testing.T) {
	for _, tc := range []struct {
		name string
		// read reads logins of the main token's main and of identity altair's altair; altairToken changes altair's token.
		read func(ctx context.Context, main, altair github.Logins, altairToken func(string)) []loginRead
		want []loginRead
	}{
		{
			name: "the main token's and an identity's logins",
			read: func(ctx context.Context, main, altair github.Logins, _ func(string)) []loginRead {
				return []loginRead{
					loginReadOf(main.Login(ctx)), loginReadOf(altair.Login(ctx)),
					{Login: main.CurrentLogin(ctx)},
					{Login: altair.IdentityLogin(ctx)},
					{Login: altair.KeptIdentityLogin(ctx)},
				}
			},
			want: []loginRead{
				{Login: "factory-bot"},
				{Login: "altair-bot"},
				{Login: "factory-bot"},
				{Login: "altair-bot"},
				{Login: "altair-bot"},
			},
		},
		{
			name: "an identity's token GitHub refuses",
			read: func(ctx context.Context, _, altair github.Logins, altairToken func(string)) []loginRead {
				altairToken("ghp_revoked_secret")
				return []loginRead{loginReadOf(altair.Login(ctx)), {Login: altair.IdentityLogin(ctx)}}
			},
			want: []loginRead{{Refused: true}, {}},
		},
		{
			name: "an identity's new token of another login",
			read: func(ctx context.Context, _, altair github.Logins, altairToken func(string)) []loginRead {
				first := loginReadOf(altair.Login(ctx))
				altairToken("ghp_vega_secret")
				return []loginRead{
					first,
					{Login: altair.CurrentLogin(ctx)},
					loginReadOf(altair.Login(ctx)),
					{Login: altair.IdentityLogin(ctx)},
				}
			},
			want: []loginRead{
				{Login: "altair-bot"},
				{},
				{Changed: &github.AccountChangedError{Identity: "altair", Login: "altair-bot", Other: "vega-bot"}},
				{Login: "altair-bot"},
			},
		},
	} {
		for _, through := range []string{"directly", "through the gateway"} {
			t.Run(tc.name+" "+through, func(t *testing.T) {
				// Given a GitHub knowing the main token, altair's and vega's, read directly or through a gateway
				standIn := newLoginStandIn(t, map[string]string{
					"ghp_main_secret": "factory-bot", "ghp_altair_secret": "altair-bot", "ghp_vega_secret": "vega-bot",
				})
				t.Setenv("ALTAIR_GITHUB_TOKEN", "ghp_altair_secret")
				altairToken := func(token string) { t.Setenv("ALTAIR_GITHUB_TOKEN", token) }
				var main, altair github.Logins
				if through == "directly" {
					main = &github.Client{BaseURL: standIn.URL, Tokens: staticTokenSource("ghp_main_secret")}
					altair = &github.Client{
						BaseURL: standIn.URL, Identity: "altair",
						Tokens: github.EnvToken{Name: "ALTAIR_GITHUB_TOKEN", LookupEnv: os.LookupEnv},
					}
				} else {
					client := identityGateway(t, standIn.Server, staticTokenSource("ghp_main_secret"),
						map[string]config.Identity{"altair": {TokenEnv: "ALTAIR_GITHUB_TOKEN"}}, io.Discard)
					main, altair = client, client.As("altair")
				}

				// When reading the logins
				got := tc.read(t.Context(), main, altair, altairToken)

				// Then the answers and kinds of error are the expected ones
				if diff := cmp.Diff(tc.want, got); diff != "" {
					t.Errorf("login reads (-want +got):\n%s", diff)
				}
			})
		}
	}
}

func TestGateway_AnUnauthorizedAnswerMakesTheTrustReadTheTokensLoginAgain(t *testing.T) {
	// Given a trust in the main token's login through a gateway, read as factory-bot
	standIn := newLoginStandIn(t, map[string]string{"ghp_main_secret": "factory-bot", "ghp_next_secret": "next-bot"})
	main := &switchableToken{token: "ghp_main_secret"}
	client := identityGateway(t, standIn.Server, main, nil, io.Discard)
	trust := github.NewTokenTrust(t.Context(), client, nil)
	before := trust.TokenLogin()

	// When the token is revoked, a read answers 401, and the token is then replaced by next-bot's
	main.set("ghp_revoked_secret")
	_, err := client.DefaultBranch(t.Context(), "acme/widgets")
	main.set("ghp_next_secret")

	// Then the trust trusted factory-bot before, and reads next-bot's login after the 401
	var unauthorized *github.UnauthorizedError
	if !errors.As(err, &unauthorized) {
		t.Fatalf("DefaultBranch = %v, want *github.UnauthorizedError", err)
	}
	if after := trust.TokenLogin(); before != "factory-bot" || after != "next-bot" {
		t.Errorf("TokenLogin = %q then %q, want factory-bot then next-bot", before, after)
	}
}

func TestGateway_AnswersNoIdentityTokenGitHubEchoes(t *testing.T) {
	const token = "ghp_identity_secret"
	for _, tc := range []struct {
		name     string
		identity func(t *testing.T) config.Identity
		call     func(ctx context.Context, altair *gateway.Client) error
	}{
		{
			name: "a comment with a token_env token",
			identity: func(t *testing.T) config.Identity {
				t.Setenv("ALTAIR_GITHUB_TOKEN", token)
				return config.Identity{TokenEnv: "ALTAIR_GITHUB_TOKEN"}
			},
			call: func(ctx context.Context, altair *gateway.Client) error {
				return altair.CreateComment(ctx, "acme/widgets", 5, "Looks good")
			},
		},
		{
			name:     "a comment with token_command output",
			identity: func(t *testing.T) config.Identity { return config.Identity{TokenCommand: tokenCommand(t, token)} },
			call: func(ctx context.Context, altair *gateway.Client) error {
				return altair.CreateComment(ctx, "acme/widgets", 5, "Looks good")
			},
		},
		{
			name:     "a login read with token_command output",
			identity: func(t *testing.T) config.Identity { return config.Identity{TokenCommand: tokenCommand(t, token)} },
			call: func(ctx context.Context, altair *gateway.Client) error {
				_, err := altair.Login(ctx)
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway, logging to logs, holding identity altair's token, which GitHub refuses echoing it
			standIn := newLoginStandIn(t, map[string]string{"ghp_main_secret": "factory-bot"})
			var logs safeBuffer
			client := identityGateway(t, standIn.Server, staticTokenSource("ghp_main_secret"),
				map[string]config.Identity{"altair": tc.identity(t)}, &logs)
			client, bodies := recorded(client)

			// When calling the action as altair
			err := tc.call(t.Context(), client.As("altair"))

			// Then it fails, and no form of the token is in the gateway's answer, the error's text or the log
			if err == nil {
				t.Fatal("the action as altair = nil, want GitHub's refusal")
			}
			for _, text := range []string{bodies.String(), err.Error(), logs.String()} {
				for _, form := range []string{token, tokenBase64(token), "secret"} {
					if strings.Contains(text, form) {
						t.Errorf("%q holds %q", text, form)
					}
				}
			}
		})
	}
}

// staticTokenSource is a main token that never changes.
type staticTokenSource string

func (s staticTokenSource) Token(context.Context) (string, error) { return string(s), nil }

func TestGateway_AnswersAnIdentitysFailingTokenSourceNamingTheVariableOrTheProgram(t *testing.T) {
	failing := filepath.Join(t.TempDir(), "mint-token")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho ghp_printed_secret\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		identity config.Identity
		want     string
	}{
		{
			name: "an unset token_env", identity: config.Identity{TokenEnv: "VEGA_GITHUB_TOKEN"},
			want: "no GitHub token: VEGA_GITHUB_TOKEN is unset or blank",
		},
		{
			name: "a failing token_command", identity: config.Identity{TokenCommand: []string{failing}},
			want: "no GitHub token: token_command " + failing + ": exit status 3",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway holding identity vega, whose token source gives no token
			t.Setenv("VEGA_GITHUB_TOKEN", "")
			standIn := newLoginStandIn(t, map[string]string{"ghp_main_secret": "factory-bot"})
			client := identityGateway(t, standIn.Server, staticTokenSource("ghp_main_secret"),
				map[string]config.Identity{"vega": tc.identity}, io.Discard)

			// When posting a comment as vega
			err := client.As("vega").CreateComment(t.Context(), "acme/widgets", 5, "Looks good")

			// Then the error is the token source's, naming the variable or the program and its exit status
			var source *github.TokenSourceError
			if !errors.As(err, &source) || source.Error() != tc.want {
				t.Errorf("CreateComment = %v, want a *github.TokenSourceError %q", err, tc.want)
			}
		})
	}
}

func TestGateway_NamesTheMainTokensVariableWhenItIsUnsetOrItsTokenIsRefused(t *testing.T) {
	const variable = "WIDGETS_GITHUB_TOKEN"
	for _, tc := range []struct {
		name, token string
		want        error
	}{
		{"unset", "", &github.TokenSourceError{Text: "no GitHub token: " + variable + " is unset or blank", Env: variable}},
		{
			"refused", "ghp_revoked",
			&github.UnauthorizedError{Source: variable, Detail: "GitHub's detail is left out by the gateway"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a gateway reading its main token from WIDGETS_GITHUB_TOKEN, in front of a GitHub that refuses any token
			t.Setenv(variable, tc.token)
			gitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			}))
			t.Cleanup(gitHub.Close)
			gw, err := gateway.New(gateway.Tokens{GitHubURL: gitHub.URL, MainEnv: variable}, gateway.Settings{},
				gateway.CopiesConfig{Dir: t.TempDir(), URL: func(string) string { return "" }}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			client, served, _ := jobBoard(t, gw)
			pull(t, gw, takerAt(served, served.URL))

			// When posting a comment with the main token
			err = client.CreateComment(t.Context(), "acme/widgets", 5, "Looks good")

			// Then the error names the variable
			var got error
			var unset *github.TokenSourceError
			var refused *github.UnauthorizedError
			switch {
			case errors.As(err, &unset):
				got = unset
			case errors.As(err, &refused):
				got = refused
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("CreateComment = %v (-want +got):\n%s", err, diff)
			}
		})
	}
}

func TestTokenEnvs_AreGitHubsTokenVariablesAndEachIdentitysTokenEnv(t *testing.T) {
	// Given an identity reading its token from ALTAIR_CREDENTIAL and one running a token_command
	identities := map[string]config.Identity{
		"altair": {TokenEnv: "ALTAIR_CREDENTIAL"},
		"vega":   {TokenCommand: []string{"vault", "read"}},
	}

	// When listing the variables a token may be read from
	got := gateway.TokenEnvs(identities)

	// Then they are GitHub's four token variables and ALTAIR_CREDENTIAL
	want := []string{"ALTAIR_CREDENTIAL", "GH_ENTERPRISE_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GITHUB_TOKEN"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("TokenEnvs (-want +got):\n%s", diff)
	}
}

func TestGateway_ReadsTheMainTokenFromTheVariableMainEnvNames(t *testing.T) {
	// Given a GitHub knowing token ghp_factory as factory-bot, FACTORY_TOKEN holding it and GITHUB_TOKEN another, and
	// a gateway whose main token is MainEnv FACTORY_TOKEN
	standIn := newLoginStandIn(t, map[string]string{"ghp_factory": "factory-bot", "ghp_other": "other-bot"})
	t.Setenv("FACTORY_TOKEN", "ghp_factory")
	t.Setenv("GITHUB_TOKEN", "ghp_other")
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, MainEnv: "FACTORY_TOKEN"}, gateway.Settings{},
		noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When reading the main token's login
	login, err := client.Login(t.Context())
	// Then it is FACTORY_TOKEN's login
	if err != nil || login != "factory-bot" {
		t.Errorf("Login = %q, %v; want factory-bot", login, err)
	}
}

func TestGateway_WithMainEnvUnsetAsksGHForNoTokenAndNamesTheVariable(t *testing.T) {
	// Given a gh on PATH printing a token GitHub knows, FACTORY_TOKEN unset, and a gateway whose MainEnv is FACTORY_TOKEN
	standIn := newLoginStandIn(t, map[string]string{"ghp_from_gh": "gh-bot"})
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho ghp_from_gh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FACTORY_TOKEN", "")
	server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, MainEnv: "FACTORY_TOKEN"}, gateway.Settings{},
		noCopies(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	client := engineClient(t, server)

	// When reading the main token's login
	login, err := client.Login(t.Context())

	// Then no login is read, the error names FACTORY_TOKEN, and nothing reached GitHub
	if login != "" || err == nil || !strings.Contains(err.Error(), "FACTORY_TOKEN") {
		t.Errorf("Login = %q, %v; want no login and an error naming FACTORY_TOKEN", login, err)
	}
	if n := standIn.requestCount(); n != 0 {
		t.Errorf("GitHub got %d requests, want none", n)
	}
}

func TestGateway_StartedAgainRefusesAnIdentitysTokenOfAnotherLoginThanTheEngineHeardFirst(t *testing.T) {
	// Given an engine that heard altair's login from a gateway, and that gateway's replacement, whose token for altair
	// belongs to vega-bot
	standIn := newLoginStandIn(t, map[string]string{"main": "main-bot", "first": "altair-bot", "second": "vega-bot"})
	newWith := func(token string) *gateway.Server {
		server, err := gateway.New(gateway.Tokens{GitHubURL: standIn.URL, Main: staticTokenSource("main")},
			gateway.Settings{
				Identities: map[string]config.Identity{"altair": {TokenCommand: tokenCommand(t, token)}}, EngineKey: "k",
			}, noCopies(t), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		return server
	}
	first := newWith("first")
	engine, served, _ := jobBoard(t, first)
	stopFirst := pull(t, first, takerAt(served, served.URL))
	if login := engine.As("altair").IdentityLogin(t.Context()); login != "altair-bot" {
		t.Fatalf("IdentityLogin = %q, want altair-bot", login)
	}
	stopFirst()
	// A call the first gateway dropped can still take a job until its handler ends, which Close waits for.
	served.Close()
	servedAgain := httptest.NewServer(served.Config.Handler)
	t.Cleanup(servedAgain.Close)
	pull(t, newWith("second"), takerAt(servedAgain, servedAgain.URL))

	// When the engine comments as altair
	err := engine.As("altair").CreateComment(t.Context(), "acme/widgets", 5, "hi")

	// Then it is refused naming both logins, and nothing is posted
	var changed *github.AccountChangedError
	if !errors.As(err, &changed) || changed.Login != "altair-bot" || changed.Other != "vega-bot" {
		t.Errorf("CreateComment = %v, want an AccountChangedError from altair-bot to vega-bot", err)
	}
	if posted := standIn.commentTokens(); len(posted) != 0 {
		t.Errorf("comments posted with %v, want none", posted)
	}
}
