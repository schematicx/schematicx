package gateway

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/jira"
)

// identityHeader names the config.yaml identity whose token the gateway calls GitHub with; without it, the main token.
// A request never carries a token: the gateway reads each one itself.
const identityHeader = "Schematicx-Identity"

// identityLoginHeader names the login the client first heard for the identity, so that a gateway started again meanwhile
// refuses the identity's token when it now belongs to another login.
const identityLoginHeader = "Schematicx-Identity-Login"

// identityLogins are the first login heard for each identity.
type identityLogins struct {
	mu     sync.Mutex
	byName map[string]string
}

func (l *identityLogins) of(identity string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byName[identity]
}

// keep keeps login as identity's when it is the first one heard for it.
func (l *identityLogins) keep(identity, login string) {
	if identity == "" || login == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byName[identity] != "" {
		return
	}
	if l.byName == nil {
		l.byName = map[string]string{}
	}
	l.byName[identity] = login
}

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
	// Main gives the main token; nil means the variable MainEnv names, or with MainEnv empty GITHUB_TOKEN, else
	// `gh auth token`.
	Main github.TokenSource
	// MainEnv names the variable holding the main token when Main is nil, read without a `gh auth token` fallback.
	MainEnv string
	// JiraSite, when set, is the Jira site the gateway reads, with the access in the variable JiraEnv names.
	JiraSite string
	JiraEnv  string
}

// Settings are what the gateway holds besides its tokens' sources.
type Settings struct {
	// Identities are the identities the gateway calls GitHub as, each with its token's source.
	Identities map[string]config.Identity
	// IdentityOrder are the names of Identities in the order their settings write them; names it leaves out follow,
	// sorted.
	IdentityOrder []string
	// MayMerge are the repos, as owner/repo, whose pull requests the gateway merges; it refuses any other's merge.
	MayMerge []string
	// Repos are the repos, as owner/repo, the gateway serves.
	Repos []string
	// EngineKey is the key the engine's jobs carry; empty means one made from the copies' secret.
	EngineKey string
	// JobGrace is how long the jobs under way when Pull's ctx ends may still run to their own end; zero ends them at once.
	JobGrace time.Duration
}

// New returns a gateway calling GitHub at tokens' address with the main token, and as each of settings' identities
// with the token from its token_env or its token_command, merging only in settings' MayMerge. It answers the engine's
// jobs under settings' EngineKey, else under a key made from the copies' secret that only Client hands out, so it stays
// the same when the gateway starts again over the same home folder. Each identity's client reads each new token's
// login before posting with it, so an identity only ever posts as its first login. It keeps the copies of the repos as
// copies says, reaching GitHub's git with the main token.
func New(tokens Tokens, settings Settings, copies CopiesConfig, logger *slog.Logger) (*Server, error) {
	// No program the gateway starts gets the Jira access.
	var hidden []string
	if tokens.JiraEnv != "" {
		hidden = []string{tokens.JiraEnv}
	}
	main := tokens.Main
	switch {
	case main != nil:
	case tokens.MainEnv != "":
		main = github.EnvToken{Name: tokens.MainEnv, LookupEnv: os.LookupEnv}
	default:
		main = github.EnvOrGH{LookupEnv: os.LookupEnv, GHToken: github.GHAuthToken("gh", hidden...)}
	}
	clients := make(map[string]*github.Client, len(settings.Identities))
	for name, identity := range settings.Identities {
		var source github.TokenSource
		switch {
		case identity.TokenEnv != "":
			source = github.EnvToken{Name: identity.TokenEnv, LookupEnv: os.LookupEnv}
		case len(identity.TokenCommand) > 0:
			source = &github.CommandToken{Argv: identity.TokenCommand, HiddenEnvs: hidden}
		default:
			continue
		}
		client := tokens.client(source)
		client.Identity = name
		clients[name] = client
	}
	var jiraClient *jira.Client
	if tokens.JiraSite != "" {
		access, ok := os.LookupEnv(tokens.JiraEnv)
		if !ok || access == "" {
			return nil, fmt.Errorf("the Jira access is missing: set %s to the access sent as Basic authorization",
				tokens.JiraEnv)
		}
		jiraClient = jira.NewClient(tokens.JiraSite, access)
	}
	copies.Token, copies.HiddenEnvs = main, hidden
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
	s.copies, s.key, s.jira = kept, cmp.Or(settings.EngineKey, kept.engineKey()), jiraClient
	s.jiraSite = jiraSiteName(tokens.JiraSite)
	s.mayMerge, s.jobGrace = mayMergeOnly(settings.MayMerge), settings.JobGrace
	s.announced = gatewayjobs.Settings{
		Identities: identityOrder(settings.IdentityOrder, clients), MayMerge: slices.Clone(settings.MayMerge),
		Repos: slices.Clone(settings.Repos),
	}
	return s, nil
}

// identityOrder are the names of clients in order, then the names order leaves out, sorted.
func identityOrder(order []string, clients map[string]*github.Client) []string {
	names := make([]string, 0, len(clients))
	for _, name := range order {
		if _, ok := clients[name]; ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(clients)) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// mayMergeOnly reports whether repos lists a repo, matched case-insensitively as GitHub matches repository names.
func mayMergeOnly(repos []string) func(repo string) bool {
	return func(repo string) bool {
		return slices.ContainsFunc(repos, func(listed string) bool { return strings.EqualFold(listed, repo) })
	}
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

// ForRun is c acting in the name of run runID, naming the run in RunHeader, so the gateway refuses what the run's grant
// does not cover and a board of gateway jobs orders the call among the run's; the identity c names stays.
func (c *Client) ForRun(runID int64) *Client {
	run := *c
	run.runID = runID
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
	c.logins.keep(c.identity, wire.Login)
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
	c.logins.keep(c.identity, wire.Login)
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
