package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/github"
)

// identityHeader names the config.yaml identity whose token the gateway calls GitHub with; without it, the main token.
// A request never carries a token: the gateway reads each one itself.
const identityHeader = "Schematicx-Identity"

type identityClientKey struct{}

// githubOf is the client for r: the one of the identity r names, else the main one.
func (s *Server) githubOf(r *http.Request) *github.Client {
	if client, ok := r.Context().Value(identityClientKey{}).(*github.Client); ok {
		return client
	}
	return s.github
}

// Tokens is where the gateway reads GitHub's tokens.
type Tokens struct {
	// GitHubURL is GitHub's API root; empty means github.DefaultBaseURL.
	GitHubURL string
	// Main gives the main token; nil means GITHUB_TOKEN, else `gh auth token`.
	Main github.TokenSource
}

// New returns a gateway calling GitHub at tokens' address with the main token, and as each of identities with the
// token from its token_env or its token_command, under a key made from the copies' secret that only Client hands out,
// so it stays the same when the gateway starts again over the same home folder. Each identity's client reads each new
// token's login before posting with it, so an identity only ever posts as its first login. It keeps the copies of the
// repos as copies says, reaching GitHub's git with the main token.
func New(tokens Tokens, identities map[string]config.Identity, copies CopiesConfig, logger *slog.Logger) (*Server,
	error,
) {
	main := tokens.Main
	if main == nil {
		main = github.EnvOrGH{LookupEnv: os.LookupEnv, GHToken: github.GHAuthToken("gh")}
	}
	clients := make(map[string]*github.Client, len(identities))
	for name, identity := range identities {
		var source github.TokenSource
		switch {
		case identity.TokenEnv != "":
			source = github.EnvToken{Name: identity.TokenEnv, LookupEnv: os.LookupEnv}
		case len(identity.TokenCommand) > 0:
			source = &github.CommandToken{Argv: identity.TokenCommand}
		default:
			continue
		}
		client := tokens.client(source)
		client.Identity = name
		clients[name] = client
	}
	copies.Token = main
	if copies.Logger == nil {
		copies.Logger = logger
	}
	kept, err := NewCopies(copies)
	if err != nil {
		return nil, err
	}
	s, err := newServer(tokens.client(main), clients, logger)
	if err != nil {
		return nil, err
	}
	s.copies, s.key = kept, kept.engineKey()
	return s, nil
}

func (t Tokens) client(source github.TokenSource) *github.Client {
	return &github.Client{BaseURL: t.GitHubURL, HTTP: &http.Client{Timeout: 30 * time.Second}, Tokens: source}
}

// Identities are the names of the identities s holds a token for, sorted.
func (s *Server) Identities() []string { return slices.Sorted(maps.Keys(s.identities)) }

// As is c naming identity in each request, so the gateway calls GitHub with that identity's token; "" is the main
// token. A name the gateway holds no token for is refused with an *UnknownIdentityError before anything reaches GitHub.
func (c *Client) As(identity string) *Client {
	as := *c
	as.identity = identity
	return &as
}

// ForRun is c acting in the name of run runID, sending authorization, the run's RunAPIAuthorization, instead of the
// engine's key, so the gateway refuses what the run's grant does not cover; the identity c names stays. It holds no
// engine key: a call with an authorization that is not run runID's sends nothing and fails with a *RunKeyError.
func (c *Client) ForRun(runID int64, authorization string) *Client {
	run := *c
	run.key = ""
	run.runID, run.authorization = runID, authorization
	return &run
}

// WithRegrant is c sending its run's grant again with regrant when the gateway answers that it holds none for the run,
// as after it started again, and then sending the call once more; the identity c names stays.
func (c *Client) WithRegrant(regrant func(context.Context) error) *Client {
	with := *c
	with.regrant = regrant
	return &with
}

// Identity is the identity c names, "" for the main token.
func (c *Client) Identity() string { return c.identity }

type loginWire struct {
	Login string `json:"login"`
}

// Login returns the login of the token's account, as the gateway's *github.Client keeps it; "" with the error while it
// is unknown. An identity's token that now belongs to another login is a *github.AccountChangedError.
func (c *Client) Login(ctx context.Context) (string, error) {
	var wire loginWire
	if err := c.send(ctx, http.MethodGet, "/gateway/v1/login", nil, &wire); err != nil {
		return "", fmt.Errorf("read the token's login: %w", err)
	}
	return wire.Login, nil
}

// CurrentLogin reads the token's login from GitHub now, even when a login is kept, and keeps it; "" while it is
// unknown.
func (c *Client) CurrentLogin(ctx context.Context) string {
	return c.readLogin(ctx, http.MethodPost, "/gateway/v1/login/current")
}

// IdentityLogin is the identity's login, the first one read for it, which stays the same while the factory runs; ""
// while none could be read yet, and then it is read again. For the main token it is the token's login.
func (c *Client) IdentityLogin(ctx context.Context) string {
	return c.readLogin(ctx, http.MethodGet, "/gateway/v1/login/identity")
}

// KeptIdentityLogin is IdentityLogin without reading again a kept read that named no login.
func (c *Client) KeptIdentityLogin(ctx context.Context) string {
	return c.readLogin(ctx, http.MethodGet, "/gateway/v1/login/kept-identity")
}

// readLogin is the login the action answers, "" when it fails.
func (c *Client) readLogin(ctx context.Context, method, action string) string {
	var wire loginWire
	if err := c.send(ctx, method, action, nil, &wire); err != nil {
		return ""
	}
	return wire.Login
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	login, err := s.githubOf(r).Login(r.Context())
	s.answer(w, r, "login", loginWire{Login: login}, err)
}

func (s *Server) currentLogin(w http.ResponseWriter, r *http.Request) {
	s.answerValue(w, "current login", loginWire{Login: s.githubOf(r).CurrentLogin(r.Context())})
}

func (s *Server) identityLogin(w http.ResponseWriter, r *http.Request) {
	s.answerValue(w, "identity login", loginWire{Login: s.githubOf(r).IdentityLogin(r.Context())})
}

func (s *Server) keptIdentityLogin(w http.ResponseWriter, r *http.Request) {
	s.answerValue(w, "kept identity login", loginWire{Login: s.githubOf(r).KeptIdentityLogin(r.Context())})
}

// TokenEnvs are the environment variables the gateway may read a token from, which no other program may get: those
// GitHub's tools read the main token from, and identities' token_env, sorted.
func TokenEnvs(identities map[string]config.Identity) []string {
	envs := []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN"}
	for _, identity := range identities {
		if identity.TokenEnv != "" && !slices.Contains(envs, identity.TokenEnv) {
			envs = append(envs, identity.TokenEnv)
		}
	}
	slices.Sort(envs)
	return envs
}
