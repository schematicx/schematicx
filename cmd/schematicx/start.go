package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	agentrun "github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/jira"
	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpclient"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/ticket"
	"github.com/schematicx/schematicx/internal/workitem"
)

type startOptions struct {
	home string
	// github is where the gateway reaches GitHub and reads the main token.
	github gateway.Tokens
	// pollInterval is the time between GitHub polls; zero means workitem.DefaultPollInterval.
	pollInterval time.Duration
	// gitHubGitURL is the address the gateway reaches a configured repo at with git; nil means gitHubGitURL's, with
	// SCHEMATICX_GITHUB_GIT_ROOT as its root.
	gitHubGitURL func(repo config.Repo) string
	// engineOnly starts no runner of the program's own and takes the runner API's key from runnerKeyEnv.
	engineOnly bool
	// gatewayWait bounds, at the stop of an engine alone, the wait for its gateway to answer the last calls; zero means
	// as long as the calls the engine took and then one request to GitHub may take.
	gatewayWait time.Duration
	// gatewayListener wraps the handler of the gateway's listener; nil serves the gateway as it is.
	gatewayListener func(http.Handler) http.Handler
	// jobLease is how long the local runner holds a job it took or extended; zero means engine.DefaultJobLease.
	jobLease time.Duration
	// dial opens every connection the program makes over HTTP of its own; nil dials directly.
	dial dialer
}

const shutdownTimeout = 5 * time.Second

// lockServer takes the home's exclusive server lock until unlock or the process ends, so a second start on the same
// home cannot fail the first one's live runs or remove their worktrees.
func lockServer(home string) (unlock func(), err error) {
	return lockFolder(filepath.Join(home, ".server.lock"), fmt.Sprintf("home %s is already served by another schematicx", home))
}

// openWithoutServer opens the home's database, migrating it only while holding the home's server lock, so a command
// never changes the schema under a running schematicx; on a fully migrated database it takes no lock.
func openWithoutServer(ctx context.Context, home string) (*sqlite.Store, error) {
	return sqlite.OpenUnlessMigrating(ctx, filepath.Join(home, "schematicx.db"), func() (func(), error) {
		return lockFolder(filepath.Join(home, ".server.lock"), fmt.Sprintf(
			"a running schematicx holds home %s: stop it, or update it, before this command can update the database", home))
	})
}

// lockFolder takes the exclusive lock of the file at path until unlock or the process ends, failing with busy when
// another process holds it.
func lockFolder(path, busy string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the lock file sits in the folder the operator names
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New(busy)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { _ = f.Close() }, nil
}

// isLoopbackListen reports whether addr's host is localhost or a loopback IP, so only this machine may reach it.
func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// browserURL is the address to open for a listener; a wildcard host is not openable, so it becomes localhost.
func browserURL(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return fmt.Sprintf("http://%s/", addr)
	}
	if host == "" || net.ParseIP(host).IsUnspecified() {
		return "http://" + net.JoinHostPort("localhost", port) + "/"
	}
	return fmt.Sprintf("http://%s/", addr)
}

// start serves the home's client and API on the config's listen address until SIGINT or SIGTERM, printing only the
// address to stdout and warning on stderr when the address's host is not loopback. It returns 2 when the config or the
// definition is invalid, and 1 when the home has no config or anything else fails before serving.
func start(opts startOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listen := func(addr string) (net.Listener, error) {
		var lc net.ListenConfig
		return lc.Listen(ctx, "tcp", addr)
	}
	return serveHome(ctx, opts, listen, stdout, stderr, logger)
}

// workItemsSettings gives GET /api/work-items and GET /api/usage the config's repositories and the definition's
// factories, and the trigger label of the first labelled station with its factory's label in the current definition,
// taking factories by key; GitHub reads as ok, with no repo unreadable, until a poller's status is set.
func workItemsSettings(cfg config.Config, def *definition.Holder) httpapi.WorkItems {
	repos := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		repos = append(repos, r.GitHub)
	}
	return httpapi.WorkItems{
		Repos:           repos,
		TriggerLabels:   func() (string, string) { return triggerLabels(*def.Current()) },
		GitHub:          func() httpapi.GitHubStatus { return httpapi.GitHubStatus{OK: true} },
		UnreadableRepos: func() []string { return nil },
		Definition:      def,
	}
}

func triggerLabels(def factory.Definition) (factoryLabel, trigger string) {
	factories := slices.SortedFunc(slices.Values(def.Factories), func(a, b factory.Factory) int {
		return strings.Compare(a.Key, b.Key)
	})
	for _, f := range factories {
		for _, st := range f.Stations {
			if st.StartsOn.Label != "" {
				return workitem.FactoryLabelPrefix + f.Key, st.StartsOn.Label
			}
		}
	}
	return "", ""
}

// newPoller polls the config's repositories for issues labelled for the definition's factories, reading them with
// issues. It trusts nobody until trustTokensLogin sets its Trust.
func newPoller(issues github.IssueClient, opts startOptions, cfg config.Config, def *definition.Holder, s *sqlite.Store,
	logger *slog.Logger,
) *workitem.Poller {
	repos := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		repos = append(repos, r.GitHub)
	}
	return &workitem.Poller{
		Tracker:    github.NewIssueTracker(issues),
		Store:      s,
		Definition: def,
		Repos:      repos,
		Interval:   opts.pollInterval,
		Logger:     logger,
		Now:        time.Now,
		Zone:       cfg.ScheduleLocation(),
	}
}

// jiraTokens is tokens reading the Jira site of cfg's jira block with the access in its token_env, when it has one.
func jiraTokens(tokens gateway.Tokens, cfg config.Config) gateway.Tokens {
	if cfg.Jira != nil {
		tokens.JiraSite, tokens.JiraEnv = cfg.Jira.Site, cfg.Jira.TokenEnv
	}
	return tokens
}

// withJira is tracker, or with cfg's jira block a tracker sending Jira's keys to Jira through client and every other
// key to tracker, so that a Jira ticket's writes never reach GitHub's parse of its key.
func withJira(tracker ticket.Tracker, cfg config.Config, client *gateway.Client) ticket.Tracker {
	if cfg.Jira == nil {
		return tracker
	}
	return ticket.Dispatch{Default: tracker, Routes: []ticket.Route{{
		Owns: jira.IsKey, Tracker: jiraTracker(cfg, client),
	}}}
}

// jiraTracker is the tracker of cfg's jira block reached through client, moving each project's tickets and sub-tasks
// to the statuses the project names.
func jiraTracker(cfg config.Config, client *gateway.Client) jira.Tracker {
	statuses := make(map[string]map[string]string, len(cfg.Jira.Projects))
	subTaskStatuses := make(map[string]jira.SubTaskStatuses, len(cfg.Jira.Projects))
	for _, p := range cfg.Jira.Projects {
		statuses[p.Key] = p.Statuses
		subTaskStatuses[p.Key] = jira.SubTaskStatuses{Done: p.SubtaskStatuses.Done, Dropped: p.SubtaskStatuses.Dropped}
	}
	return jira.NewTracker(client.Jira(cfg.Jira.Site), cfg.Jira.Site).WithStatuses(statuses).
		WithSubTaskStatuses(subTaskStatuses)
}

// jiraComments comments on the tickets of cfg's jira block through client; nil without a jira block.
func jiraComments(cfg config.Config, client *gateway.Client) workitem.TicketCommenter {
	if cfg.Jira == nil {
		return nil
	}
	return jiraTracker(cfg, client)
}

// newJiraPoller polls the projects of cfg's jira block for tickets labelled for the definition's factories, reading
// them through client, each admitted as a work item of its project's repo and only on labels of the block's trusted
// accounts; nil without a jira block.
func newJiraPoller(client *gateway.Client, opts startOptions, cfg config.Config, def *definition.Holder,
	s *sqlite.Store, logger *slog.Logger,
) *workitem.Poller {
	if cfg.Jira == nil {
		return nil
	}
	projects := make([]string, 0, len(cfg.Jira.Projects))
	repoOf := make(map[string]string, len(cfg.Jira.Projects))
	for _, p := range cfg.Jira.Projects {
		projects = append(projects, p.Key)
		repoOf[p.Key] = servedRepoName(cfg, p.Repo)
	}
	return &workitem.Poller{
		Tracker: jiraTracker(cfg, client), Trust: jira.NewTrust(cfg.Jira.TrustedAccountIDs),
		Store: s, Definition: def, Repos: projects,
		RepoOf: repoOf, WritesOf: jira.TrackerName, Comments: jiraComments(cfg, client), Interval: opts.pollInterval,
		Logger: logger.With("tracker", jira.TrackerName), Now: time.Now,
		Zone: cfg.ScheduleLocation(), ProblemOf: jiraProblem(cfg.Jira.TokenEnv),
		ListProblemOf: jiraListProblem,
	}
}

// servedRepoName is repo as cfg's repos write it, which a jira project may name in another case.
func servedRepoName(cfg config.Config, repo string) string {
	for _, r := range cfg.Repos {
		if strings.EqualFold(r.GitHub, repo) {
			return r.GitHub
		}
	}
	return repo
}

// pollJira reads the account of the gateway's Jira access, trying again every interval until it can, so that a refused
// access shows, and then runs poller until ctx ends.
func pollJira(ctx context.Context, poller *workitem.Poller, client gateway.JiraClient, interval time.Duration,
	logger *slog.Logger,
) {
	if interval <= 0 {
		interval = workitem.DefaultPollInterval
	}
	for {
		_, err := client.Myself(ctx)
		if err == nil {
			poller.Run(ctx)
			return
		}
		if ctx.Err() != nil {
			return
		}
		poller.NoteFailure(&jiraAccountError{err: err})
		logger.Error("read the Jira account of the gateway's access; Jira is not polled until it is known", "err", err)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// unknownLoginWarning is printed once at start when the token's login cannot be learned.
const unknownLoginWarning = "warning: could not learn the GitHub token's login; only trusted_logins are trusted"

// trustTokensLogin trusts the login of client's token, as the gateway keeps it, and the listed logins. It reads the
// login once now and, when it is unknown, warns on stderr; while it stays unknown, only the listed logins are trusted.
func trustTokensLogin(ctx context.Context, client *gateway.Client, listed []string, stderr io.Writer,
	logger *slog.Logger,
) *github.Trust {
	login, err := client.Login(ctx)
	if login == "" && ctx.Err() == nil {
		logger.Info("read the GitHub token's login", "err", err)
		fmt.Fprintln(stderr, unknownLoginWarning)
	}
	return github.NewTokenTrust(ctx, client, listed)
}

// laterTrust is the poller's trust once trustTokensLogin has made it, trusting nobody until then. It lets the engine
// start while the token's login is still being read.
type laterTrust struct {
	trust atomic.Pointer[github.Trust]
}

func (l *laterTrust) set(t *github.Trust) { l.trust.Store(t) }

// Trusted reports whether the poller's trust trusts login; nobody is trusted before it is set.
func (l *laterTrust) Trusted(login string) bool { return l.trust.Load().Trusted(login) }

// TokenLogin returns the token's login once the poller's trust is set, "" until then.
func (l *laterTrust) TokenLogin() string { return l.trust.Load().TokenLogin() }

// Resolved is the poller's trust with the token's login read once with ctx, nil before the poller's trust is set.
func (l *laterTrust) Resolved(ctx context.Context) *github.Trust { return l.trust.Load().Resolved(ctx) }

// CurrentLogin reads the set trust's token login from GitHub now, "" while it is unknown.
func (l *laterTrust) CurrentLogin(ctx context.Context) string {
	return l.trust.Load().CurrentLogin(ctx)
}

// IsOwnComment reports whether schematicx wrote the comment, false before the poller's trust is set.
func (l *laterTrust) IsOwnComment(author, body string) bool {
	return l.trust.Load().IsOwnComment(author, body)
}

// identityClients are client as each identity the gateway holds a token for.
func identityClients(client *gateway.Client, names []string) map[string]*gateway.Client {
	clients := make(map[string]*gateway.Client, len(names))
	for _, name := range names {
		clients[name] = client.As(name)
	}
	return clients
}

// runClients turns a run into the gateway's clients its tools act with, in its name, sending the run's grant again with
// regrant when the gateway holds none for it.
func runClients(client *gateway.Client, identities map[string]*gateway.Client, cfg config.Config,
) func(runID int64, regrant func(context.Context) error) agentrun.RunClients {
	return func(runID int64, regrant func(context.Context) error) agentrun.RunClients {
		run := client.ForRun(runID).WithRegrant(regrant)
		posters := make(map[string]agentrun.Poster, len(identities))
		for name := range identities {
			posters[name] = run.As(name)
		}
		tracker := withJira(github.NewIssueTracker(run).WithLogin(client.CurrentLogin), cfg, client)
		return agentrun.RunClients{Pulls: run, Posters: posters, Tickets: tracker, Issues: tracker}
	}
}

func identityPosters(clients map[string]*gateway.Client) map[string]agentrun.Identity {
	posters := make(map[string]agentrun.Identity, len(clients))
	for name, client := range clients {
		posters[name] = client
	}
	return posters
}

func identityLogins(clients map[string]*gateway.Client) []github.Logins {
	logins := make([]github.Logins, 0, len(clients))
	for _, name := range slices.Sorted(maps.Keys(clients)) {
		logins = append(logins, clients[name])
	}
	return logins
}

// checkIdentityLogins reads each identity's login with read and refuses one GitHub refuses the token of, one that is
// mainLogin, and one shared by two identities, comparing logins without case: the engine tells an identity's posts
// apart by its login. A login that cannot be read is warned of on stderr and left for its client to read later;
// mainLogin "" is unknown. An identity whose new token is another login's counts with its first login. checked is
// whether every login was known. It returns ctx's error once ctx is done.
func checkIdentityLogins(ctx context.Context, mainLogin string, identities map[string]*gateway.Client,
	stderr io.Writer, logger *slog.Logger, read func(context.Context, *gateway.Client) (string, error),
) (checked bool, err error) {
	byLogin := map[string][]string{}
	var problems []string
	checked = mainLogin != ""
	for _, name := range slices.Sorted(maps.Keys(identities)) {
		login, err := read(ctx, identities[name])
		var unauthorized *github.UnauthorizedError
		var changed *github.AccountChangedError
		switch {
		case errors.As(err, &changed):
			// Its first login stays its own; the new token is refused at each send, not here.
			login = changed.Login
		case errors.As(err, &unauthorized):
			problems = append(problems, fmt.Sprintf("identity %s: GitHub refused its token (401 Unauthorized)", name))
			continue
		case login == "" && ctx.Err() != nil:
			return false, fmt.Errorf("read identity %s's login: %w", name, ctx.Err())
		case login == "":
			logger.Info("read an identity's GitHub login", "identity", name, "err", err)
			fmt.Fprintf(stderr, "warning: could not learn identity %s's GitHub login; it is read again later\n", name)
			checked = false
			continue
		}
		if mainLogin != "" && strings.EqualFold(login, mainLogin) {
			problems = append(problems, fmt.Sprintf("identity %s has the GitHub login %s, the main token's login", name, login))
		}
		key := strings.ToLower(login)
		byLogin[key] = append(byLogin[key], name+" ("+login+")")
	}
	for _, key := range slices.Sorted(maps.Keys(byLogin)) {
		if names := byLogin[key]; len(names) > 1 {
			problems = append(problems, fmt.Sprintf("identities %s share the GitHub login %s",
				strings.Join(names, ", "), key))
		}
	}
	if len(problems) > 0 {
		return false, fmt.Errorf("refuse to start: an identity's login must differ from the main login and from "+
			"the other identities':\n  %s", strings.Join(problems, "\n  "))
	}
	return checked, nil
}

// keptLogin is client's login as the gateway's Login keeps it.
func keptLogin(ctx context.Context, client *gateway.Client) (string, error) { return client.Login(ctx) }

// freshLogin is client's login, read from GitHub again when the kept read named none.
func freshLogin(ctx context.Context, client *gateway.Client) (string, error) {
	if login, err := client.Login(ctx); login != "" {
		return login, err
	}
	client.CurrentLogin(ctx)
	return client.Login(ctx)
}

func identityNames(cfg config.Config) []string {
	return slices.Sorted(maps.Keys(cfg.Identities))
}

// toolServers connects the engine's runs to MCP servers with mcpclient, on the gateway's side of the engine.
type toolServers struct {
	log *slog.Logger
	// hidden are the variables only the gateway reads, which Connect refuses a server naming.
	hidden []string
	// access holds the access of the servers signed in to with `schematicx mcp connect`.
	access mcpauth.Store
	// allows is nil when a run's live grant at the gateway names a server's tool.
	allows func(ctx context.Context, runID int64, server, tool string) error
}

// allowsLogged is allows logging each refusal: one of a run that ended is refused before it reaches the gateway.
func (t toolServers) allowsLogged(ctx context.Context, runID int64, server, tool string) error {
	err := t.allows(ctx, runID, server, tool)
	if err != nil {
		t.log.Warn("refused an MCP tool", "run", runID, "server", server, "tool", tool, "err", err)
	}
	return err
}

// Connect connects to servers with mcpclient.Connect, giving a server at a URL without token_env its stored access
// when it was signed in to. Such a server that refuses its access, or has none, answers a *mcpclient.SignInNeededError
// naming it, which the engine holds the run for. A tool the run's grant does not name is refused before anything is
// connected, and the client checks each listing and call against the grant as it is then.
func (t toolServers) Connect(ctx context.Context, runID int64, servers []mcpclient.Server) (agentrun.ToolClient,
	error,
) {
	if runID != 0 {
		for _, s := range servers {
			for _, tool := range s.Tools {
				if err := t.allowsLogged(ctx, runID, s.Name, tool); err != nil {
					return nil, err
				}
			}
		}
	}
	servers = slices.Clone(servers)
	for i, s := range servers {
		if s.URL == "" || s.TokenEnv != "" {
			continue
		}
		if _, err := t.access.LoadFor(s.Name, s.URL); err == nil {
			servers[i].Access = t.access.Source(s.Name, s.URL)
		} else if !errors.Is(err, mcpauth.ErrNotSignedIn) {
			return nil, err
		}
	}
	client, err := mcpclient.Connect(ctx, t.log, servers, t.hidden...)
	if err != nil {
		return nil, err
	}
	return grantedTools{client: client, runID: runID, servers: servers, allows: t.allowsLogged}, nil
}

// grantedTools lists and calls only the tools of client that run runID's grant names at the time, so a run that ended
// loses them while still connected.
type grantedTools struct {
	client  *mcpclient.Client
	runID   int64
	servers []mcpclient.Server
	allows  func(ctx context.Context, runID int64, server, tool string) error
}

// Tools lists nothing, without asking any server, once run runID's grant no longer names every tool it connected to,
// as after the run ended.
func (g grantedTools) Tools(ctx context.Context) ([]mcpclient.Tool, error) {
	if !g.stillGranted(ctx) {
		return nil, nil
	}
	tools, err := g.client.Tools(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tools, func(tool mcpclient.Tool) bool {
		return g.allows(ctx, g.runID, tool.Server, tool.Name) != nil
	}), nil
}

// stillGranted reports whether run runID's grant still names every tool it connected to; true outside a run.
func (g grantedTools) stillGranted(ctx context.Context) bool {
	if g.runID == 0 {
		return true
	}
	for _, s := range g.servers {
		for _, tool := range s.Tools {
			if g.allows(ctx, g.runID, s.Name, tool) != nil {
				return false
			}
		}
	}
	return true
}

func (g grantedTools) Call(ctx context.Context, server, tool string, args json.RawMessage) (mcpclient.Result, error) {
	if err := g.allows(ctx, g.runID, server, tool); err != nil {
		return mcpclient.Result{}, err
	}
	return g.client.Call(ctx, server, tool, args)
}

func (g grantedTools) Close() error { return g.client.Close() }

func mcpServerNames(cfg config.Config) []string {
	return mcpNames(cfg.MCPServers)
}

func outsideReviewerNames(cfg config.Config) []string {
	return slices.Sorted(maps.Keys(cfg.OutsideReviewers))
}

func servedRepos(cfg config.Config) []string {
	served := make([]string, len(cfg.Repos))
	for i, repo := range cfg.Repos {
		served[i] = repo.GitHub
	}
	return served
}

// gatewayListen is the gateway's address: only this machine may reach it. Its API answers only a holder of its key, and
// a git fetch under gateway.GitPrefix only a granted run's key or the runner's own.
const gatewayListen = "127.0.0.1:0"

// gitHubGitURL gives the address of a repo on GitHub for git, <root>/<owner>/<repo>.git from its owner/repo and never
// from its clone's origin, so the key goes to GitHub alone. root "" is https://github.com; another stands in for it,
// as the end-to-end tests' folder of bare repos does.
func gitHubGitURL(root string) func(repo config.Repo) string {
	if root == "" {
		root = "https://github.com"
	}
	return func(repo config.Repo) string { return strings.TrimSuffix(root, "/") + "/" + repo.GitHub + ".git" }
}

// gatewayCopies are the gateway's copies of cfg's repos under <home>/gateway, with the configured repos' places on
// GitHub as the only repos it serves.
func gatewayCopies(home string, cfg config.Config, opts startOptions) gateway.CopiesConfig {
	placeOf := opts.gitHubGitURL
	if placeOf == nil {
		placeOf = gitHubGitURL(os.Getenv("SCHEMATICX_GITHUB_GIT_ROOT"))
	}
	places := make(map[string]string, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		places[strings.ToLower(repo.GitHub)] = placeOf(repo)
	}
	return gateway.CopiesConfig{
		Dir: filepath.Join(home, "gateway"),
		URL: func(repo string) string { return places[strings.ToLower(repo)] },
	}
}

// startGateway serves a gateway reaching GitHub as tokens says, with the main token and as each of settings'
// identities, and keeping copies, on a listener of its own until stop, which serves only the copies to runners, through
// wrap when it is not nil. It answers the gateway and the listener's URL.
func startGateway(ctx context.Context, tokens gateway.Tokens, settings gateway.Settings, copies gateway.CopiesConfig,
	wrap func(http.Handler) http.Handler, logger *slog.Logger,
) (*gateway.Server, string, func(context.Context) error, error) {
	gw, err := gateway.New(tokens, settings, copies, logger)
	if err != nil {
		return nil, "", nil, err
	}
	if err := gw.Copies().DropRunRefs(ctx); err != nil {
		return nil, "", nil, fmt.Errorf("start the gateway: %w", err)
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", gatewayListen)
	if err != nil {
		return nil, "", nil, fmt.Errorf("listen for the gateway on %s: %w", gatewayListen, err)
	}
	var handler http.Handler = gw
	if wrap != nil {
		handler = wrap(gw)
	}
	unused := newConns{conns: map[net.Conn]struct{}{}}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		// Shutdown stops the gateway last and bounds its wait, so a write the engine sends at shutdown runs to its end.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
		ConnState:   unused.track,
	}
	// Shutdown waits up to 5 seconds on a connection that has sent nothing yet; such a connection carries no request.
	server.RegisterOnShutdown(unused.closeAll)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	stop := func(ctx context.Context) error {
		if err := server.Shutdown(ctx); err != nil {
			return fmt.Errorf("shut the gateway down: %w", err)
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve the gateway on %s: %w", listener.Addr(), err)
		}
		return nil
	}
	return gw, "http://" + listener.Addr().String(), stop, nil
}

// pullGatewayJobs has gw carry out board's jobs, taken with taker, until the stop it returns. Once the pull ends the
// board is closed, so a call sent after it fails at once instead of waiting for a gateway that takes no more jobs.
func pullGatewayJobs(ctx context.Context, gw *gateway.Server, board *gatewayjobs.Board, taker *gatewayjobs.Taker,
	logger *slog.Logger,
) func() {
	// Not ended by ctx: the engine's last calls to GitHub, after the signal, still need the gateway to take them.
	pullCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	pulled := make(chan struct{})
	go func() {
		defer close(pulled)
		defer board.Close()
		if err := gw.Pull(pullCtx, taker); err != nil {
			logger.Error("carry out the engine's gateway jobs", "err", err)
		}
	}()
	return sync.OnceFunc(func() {
		stop()
		<-pulled
	})
}

// afterClosed is h serving each request once ready is closed, or answering 503 when its context ends first.
func afterClosed(ready <-chan struct{}, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-ready:
			h.ServeHTTP(w, r)
		case <-r.Context().Done():
			http.Error(w, "the engine is still starting", http.StatusServiceUnavailable)
		}
	})
}

// newConns are a server's connections that have sent nothing yet.
type newConns struct {
	mu    sync.Mutex
	conns map[net.Conn]struct{}
	// closing is set by closeAll: Serve may report a connection it accepted before shutdown only after the sweep.
	closing bool
}

func (n *newConns) track(conn net.Conn, state http.ConnState) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if state == http.StateNew {
		if n.closing {
			_ = conn.Close()
			return
		}
		n.conns[conn] = struct{}{}
	} else {
		delete(n.conns, conn)
	}
}

func (n *newConns) closeAll() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closing = true
	for conn := range n.conns {
		_ = conn.Close()
	}
}

// readThroughGateway sets workItems' pull request and checks reads, and its definition editor's pull requests, to
// call GitHub through reads, its editor checking posts_as against identities.
func readThroughGateway(workItems *httpapi.WorkItems, cfg config.Config, identities []string, reads *gateway.Client) {
	workItems.Pulls = reads
	workItems.Editor = factoryedit.New(cfg.Definition, servedRepos(cfg), identities, outsideReviewerNames(cfg),
		mcpServerNames(cfg), "", reads)
}

// later is a handler served by *h once ready is closed, which must happen after *h is set.
func later(h *http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*h).ServeHTTP(w, r) })
}

// serveHome serves until ctx is done, then shuts the server down and returns 0; listen opens the config's address.
// The engine is built from the settings its gateway announces: for start, the gateway it runs in its own program from
// config.yaml; for the engine alone, `schematicx gateway start`, which it waits for.
func serveHome(ctx context.Context, opts startOptions, listen func(addr string) (net.Listener, error),
	stdout, stderr io.Writer, logger *slog.Logger,
) int {
	runnerKey, err := opts.runnerKey()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	home, err := resolveHome(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	configPath := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "home %s has no config.yaml; run `schematicx init` first\n", home)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if opts.engineOnly {
		if refusal := refuseGatewaysSettings(cfg); refusal != "" {
			fmt.Fprintln(stderr, refusal)
			return 2
		}
	} else if def, err := definition.NewHolder(cfg.Definition, servedRepos(cfg), identityNames(cfg),
		outsideReviewerNames(cfg), mcpServerNames(cfg), logger); err != nil {
		// The gateway of the program's own announces config.yaml's identities, so the definition is checked before
		// anything listens.
		printDefinitionError(stderr, cfg.Definition, err)
		return 2
	} else if problems := definition.CheckJiraStatuses(*def.Current(), jiraStatusStations(cfg)); len(problems) > 0 {
		printDefinitionError(stderr, cfg.Definition, problems)
		return 2
	}
	if !isLoopbackListen(cfg.Listen) {
		fmt.Fprintf(stderr, "warning: listening on %s, which more than this machine may reach; sessions last %d days\n",
			cfg.Listen, cfg.SessionIdleDays)
	}
	unlock, err := lockServer(home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer unlock()
	s, err := sqlite.Open(ctx, filepath.Join(home, "schematicx.db"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer func() {
		if err := s.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()
	events := &agentrun.Events{}
	listener, err := listen(cfg.Listen)
	if err != nil {
		fmt.Fprintf(stderr, "listen on %s: %v\n", cfg.Listen, err)
		return 1
	}
	trust := &laterTrust{}
	// Set once every identity's login is read and none repeats the main login or another's; until then nothing is
	// posted as an identity, nobody starts work and no approval counts.
	var identitiesChecked atomic.Bool
	// The engine's calls reach the gateway as jobs it takes from the engine's server; its listener serves git alone.
	board := gatewayjobs.NewBoard()
	var gw *gateway.Server
	var gatewayURL string
	throughGateway := gateway.NewClient(runnerKey, board)
	gatewayJobsKey := runnerKey
	if !opts.engineOnly {
		// The gateway keeps one client per token, so a 401 on any call makes the poller's trust read the login again.
		var stopGateway func(context.Context) error
		gw, gatewayURL, stopGateway, err = startGateway(ctx, jiraTokens(opts.github, cfg), gatewaySettings(cfg),
			gatewayCopies(home, cfg, opts), opts.gatewayListener, logger)
		if err != nil {
			_ = listener.Close()
			fmt.Fprintln(stderr, err)
			return 1
		}
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
			defer cancel()
			if err := stopGateway(stopCtx); err != nil {
				logger.Error("stop the gateway", "err", err)
			}
		}()
		throughGateway = gw.Client(board)
		gatewayJobsKey = rand.Text()
	}
	// The program's own runner ends its turns through the server after the gate has closed, so that its runs end too.
	localRunnerKey := rand.Text()
	gate := &httpapi.Gate{Long: httpapi.LongCall, Through: func(r *http.Request) bool {
		return subtle.ConstantTimeCompare([]byte(r.Header.Get(localRunnerHeader)), []byte(localRunnerKey)) == 1
	}}
	// Both are set before recovered is closed, once the gateway's settings have built the engine.
	var runnerAPI, app http.Handler
	rest := http.NewServeMux()
	recovered := make(chan struct{})
	// A runner's call on a job it took before the restart would be refused for good before Recover restored the job.
	rest.Handle(runner.ProtocolPath, gate.Wrap(afterClosed(recovered, later(&runnerAPI))))
	if gw != nil {
		// The program's own runner fetches from and hands in to the gateway's copies at the engine's one address, under
		// the gateway's own auth.
		rest.Handle(gateway.GitPrefix, gw)
	}
	appOnceRecovered := afterClosed(recovered, later(&app))
	gatewayKnown := make(chan struct{})
	if opts.engineOnly {
		appOnceRecovered = refusedUntil(gatewayKnown, appOnceRecovered)
	}
	rest.Handle("/", gate.Wrap(appOnceRecovered))
	unused := newConns{conns: map[net.Conn]struct{}{}}
	// The calls the gate took before the stop still need their contexts through the drain; the gate ends them after it.
	serveCtx, stopServing := context.WithCancel(context.WithoutCancel(ctx))
	defer stopServing()
	announced := newFirstSettings(logger)
	jobsHandler := gatewayjobs.NewHandler(board, gatewayJobsKey, logger)
	jobsHandler.OnSettings = announced.announce
	server := engineServer(serveCtx, jobsHandler, rest, logger)
	server.ConnState = unused.track
	// The runner's client may leave a connection that sent nothing, which Shutdown would wait 5 seconds on.
	server.RegisterOnShutdown(unused.closeAll)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	engineURL := strings.TrimSuffix(browserURL(listener.Addr()), "/")
	// The engine alone closes the board at its end, so a call sent after it fails at once.
	stopPulling := sync.OnceFunc(board.Close)
	if gw != nil {
		// The runner and the gateway call this server directly, so neither their calls nor the keys go through a proxy.
		stopPulling = pullGatewayJobs(ctx, gw, board, &gatewayjobs.Taker{
			BaseURL: engineURL, Key: gatewayJobsKey, HTTP: &http.Client{Transport: directTransport(opts.dial)}, Logger: logger,
		}, logger)
	}
	// Deferred before the engine's, poller's and runner's ends, so it runs after them: they call GitHub until then.
	defer stopPulling()
	var settings gatewayjobs.Settings
	select {
	case settings = <-announced.got:
	case err := <-served:
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		return 1
	case <-ctx.Done():
		_ = listener.Close()
		return 0
	}
	close(gatewayKnown)
	if err := checkAnnounced(cfg, settings); err != nil {
		_ = listener.Close()
		fmt.Fprintf(stderr, "refuse to start: %v\n", err)
		return 1
	}
	def, err := definition.NewHolder(cfg.Definition, servedRepos(cfg), settings.Identities, outsideReviewerNames(cfg),
		mcpServerNames(cfg), logger)
	if err != nil {
		_ = listener.Close()
		printDefinitionError(stderr, cfg.Definition, err)
		return 2
	}
	if problems := definition.CheckJiraStatuses(*def.Current(), jiraStatusStations(cfg)); len(problems) > 0 {
		_ = listener.Close()
		printDefinitionError(stderr, cfg.Definition, problems)
		return 2
	}
	workItems := workItemsSettings(cfg, def)
	readThroughGateway(&workItems, cfg, settings.Identities, throughGateway)
	servers := newMCPReloader(configPath, cfg.MCPServers, logger, def.SetMCPServers, workItems.Editor.SetMCPServers)
	tracker := withJira(github.NewIssueTracker(throughGateway).WithLogin(throughGateway.CurrentLogin), cfg,
		throughGateway)
	identities := identityClients(throughGateway, settings.Identities)
	var work *runner.Work
	if gw != nil {
		work = localWork(home, cfg, gatewayURL, logger)
		work.CurrentHiddenEnvs = servers.HiddenEnvs
		work.Authorization = gw.Copies().RunnerAuthorization()
		for _, hook := range work.HooksLeftBehind(ctx) {
			fmt.Fprintf(stderr, "warning: %s does not run before pushes; only a pre-push hook under a core.hooksPath "+
				"inside the repo does\n", hook)
		}
	}
	engine := &agentrun.Engine{
		Store: s, Definition: def, Repos: repoNames(cfg), Logger: logger, Now: time.Now,
		Events: events, Listen: listener.Addr().String(), DesignHosts: cfg.DesignHosts,
		Issues: tracker, Tickets: tracker, TicketComments: cfg.Jira != nil, Labels: tracker,
		Pulls: throughGateway, Remote: throughGateway, Trust: trust, ForRun: runClients(throughGateway, identities, cfg),
		MayMerge: settings.MayMerge, Posters: identityPosters(identities), JobLease: opts.jobLease,
		PostersChecked: identitiesChecked.Load, OutsideReviewers: cfg.OutsideReviewers,
		IdentityOrder: settings.Identities, OutsideReviewerOrder: cfg.OutsideReviewerOrder,
		MCPServers: servers.Servers, ToolServers: toolServers{
			log: logger, hidden: gatewayEnvs(cfg), access: mcpauth.NewStore(home),
			allows: throughGateway.AllowsTool,
		},
	}
	if work != nil {
		// The program's own runner stops with it, so its runs cannot go on after a restart.
		engine.ProcessHolder = runner.DefaultHolder
	}
	jiraPoller := newJiraPoller(throughGateway, opts, cfg, def, s, logger)
	poller := newPoller(throughGateway, opts, cfg, def, s, logger)
	poller.Created = events.Changed
	poller.Paused = func() bool {
		_, paused := engine.Paused()
		return paused
	}
	poller.Admit = engine.Admit
	if jiraPoller != nil {
		jiraPoller.Created, jiraPoller.Paused, jiraPoller.Admit = poller.Created, poller.Paused, poller.Admit
		jiraPoller.ReadingChanged = func() { events.Changed("") }
		workItems.Jira = func() httpapi.GitHubStatus { return httpapi.GitHubStatusOf(jiraPoller.Problem()) }
	}
	poller.ReadingChanged = func() { events.Changed("") }
	poller.AfterPass = func(ctx context.Context) {
		servers.Servers()
		if err := engine.CheckWaits(ctx); err != nil && ctx.Err() == nil {
			logger.Error("check waits", "err", err)
		}
		engine.MirrorPullRequestsOnTickets(ctx)
	}
	workItems.GitHub = func() httpapi.GitHubStatus { return httpapi.GitHubStatusOf(poller.Problem()) }
	workItems.UnreadableRepos = poller.UnreadableRepos
	runnerAPI = httpapi.NewRunner(engine, runnerKey, logger)
	app = httpapi.New(logger, s, events, listener.Addr().String(), cfg.SessionIdleDays, time.Now, workItems, engine,
		engine, engine)
	// Deferred first so it runs last: the poller's CheckWaits and the engine both start measures, whose actions no
	// runner answers any more by then.
	defer engine.StopMeasures()
	// Recover's calls to the gateway go as jobs it takes from this server, so the server serves and the gateway pulls
	// first, while the app's requests wait for Recover. The runs it goes on with end with the engine's own, so a stop
	// for a refused identity also leaves their turns to their runners and Run's wait for them ends.
	// The runs go on until the calls the gate took before the stop have ended, as those calls carry them on.
	runCtx, stopRunning := context.WithCancel(context.WithoutCancel(ctx))
	defer stopRunning()
	stopRecovering := context.AfterFunc(ctx, stopRunning)
	if err := engine.Recover(runCtx); err != nil {
		_ = listener.Close()
		fmt.Fprintln(stderr, err)
		return 1
	}
	stopRecovering()
	close(recovered)
	pollCtx, stopPolling := context.WithCancel(ctx)
	polled := make(chan struct{})
	refused := make(chan error, 1)
	go func() {
		defer close(polled)
		tokenTrust := trustTokensLogin(pollCtx, throughGateway, cfg.TrustedLogins, stderr, logger)
		mainLogin, _ := throughGateway.Login(pollCtx)
		checked, err := checkIdentityLogins(pollCtx, mainLogin, identities, stderr, logger, keptLogin)
		if err != nil {
			if pollCtx.Err() == nil {
				refused <- err
			}
			return
		}
		tokenTrust = tokenTrust.WithIdentities(identityLogins(identities)...)
		identitiesChecked.Store(checked || len(identities) == 0)
		if !checked && len(identities) > 0 {
			// A login read later may still repeat another, so the check runs again after each pass until it has found
			// every login and no repeat.
			tokenTrust = tokenTrust.WithGate(identitiesChecked.Load)
			afterPass := poller.AfterPass
			poller.AfterPass = func(ctx context.Context) {
				if afterPass != nil {
					afterPass(ctx)
				}
				if checked {
					return
				}
				mainLogin := tokenTrust.Resolved(ctx).TokenLogin()
				checked, err = checkIdentityLogins(ctx, mainLogin, identities, io.Discard, logger, freshLogin)
				switch {
				case err != nil && ctx.Err() == nil:
					checked = true
					refused <- err
					stopPolling()
				case checked:
					identitiesChecked.Store(true)
				}
			}
		}
		trust.set(tokenTrust)
		poller.Trust = tokenTrust
		poller.Run(pollCtx)
	}()
	jiraPolled := make(chan struct{})
	go func() {
		defer close(jiraPolled)
		if jiraPoller != nil {
			pollJira(pollCtx, jiraPoller, throughGateway.Jira(cfg.Jira.Site), opts.pollInterval, logger)
		}
	}()
	defer func() {
		stopPolling()
		<-polled
		<-jiraPolled
	}()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		engine.Run(runCtx)
	}()
	defer func() {
		stopRunning()
		<-ran
	}()
	tookJobs := make(chan struct{})
	if work == nil {
		close(tookJobs)
	} else {
		go func() {
			defer close(tookJobs)
			runLocal(runCtx, engineURL, runnerKey, localRunnerKey, work, cfg.MaxWorking, opts.jobLease/3, opts.dial, logger)
		}()
	}
	defer func() {
		stopRunning()
		<-tookJobs
	}()
	measured := make(chan struct{})
	go func() {
		defer close(measured)
		engine.MeasureUnmeasured(runCtx)
	}()
	defer func() {
		stopRunning()
		<-measured
	}()
	fmt.Fprintln(stdout, browserURL(listener.Addr()))
	code := 0
	select {
	case err := <-served:
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		// The gateway takes its jobs through the lost listener, so the board closes before the ends wait on it.
		stopPulling()
		return 1
	case err := <-refused:
		fmt.Fprintln(stderr, err)
		code = 1
	case <-ctx.Done():
	}
	// From here the engine starts no new work and takes no new call, and the calls it took end, within a few seconds,
	// before its runs are left to their runners: a finish, a question or a GitHub post an agent handed in is carried
	// out first.
	engine.StopStarting()
	if opts.engineOnly {
		// A gateway that is away answers no job, and the end of a run's grant waits for its answer without a limit.
		away := time.AfterFunc(cmp.Or(opts.gatewayWait, gatewayDrain+shutdownTimeout), stopPulling)
		defer away.Stop()
	}
	drainCtx, drained := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	gate.Close(drainCtx)
	drained()
	// The runner reaches the engine through the server, so it sends its turns' ends before the server stops.
	stopRunning()
	<-tookJobs
	// The gateway takes the GitHub calls of the engine and the poller from the server, so they end before it stops.
	<-ran
	<-measured
	stopPolling()
	<-polled
	stopPulling()
	stopServing()
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(stderr, "shut down: %v\n", err)
		return 1
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		return 1
	}
	return code
}

// dialer opens a connection to addr on network, as net.Dialer's DialContext does.
type dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// directTransport reaches its addresses through dial, or a net.Dialer when it is nil, and never through a proxy, so
// that neither the calls nor the keys they carry pass one.
func directTransport(dial dialer) *http.Transport {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return &http.Transport{
		DialContext: dial, MaxIdleConns: 100, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second,
	}
}

// runnerClient is the runner's client of the engine at baseURL, dialled directly through dial.
func runnerClient(baseURL, key string, dial dialer, logger *slog.Logger) *runner.Client {
	return &runner.Client{BaseURL: baseURL, Key: key, HTTP: &http.Client{Transport: directTransport(dial)}, Logger: logger}
}

// localRunnerHeader carries the key of the program's own runner, whose calls a stopping engine still takes.
const localRunnerHeader = "Schematicx-Local-Runner"

// withHeader sends each request through base with the header name set to value.
type withHeader struct {
	base        http.RoundTripper
	name, value string
}

func (h withHeader) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set(h.name, h.value)
	return h.base.RoundTrip(out)
}

// runLocal runs the program's own runner on work with places until ctx ends, taking the jobs of the engine at engineURL
// with key and extending each job's lease every extendEvery, or runner.DefaultExtendEvery when it is zero.
func runLocal(ctx context.Context, engineURL, key, localKey string, work *runner.Work, places int,
	extendEvery time.Duration, dial dialer, logger *slog.Logger,
) {
	jobs := runnerClient(engineURL, key, dial, logger)
	jobs.HTTP.Transport = withHeader{base: jobs.HTTP.Transport, name: localRunnerHeader, value: localKey}
	// The agents reach the engine's MCP endpoints through the relay; their clones keep the gateway's listener as origin.
	local := &runner.Local{
		Jobs: jobs, Work: work, Places: places, ExtendEvery: extendEvery, Logger: logger,
		Relay: &runner.Relay{Dial: dial, Logger: logger},
	}
	if err := local.Run(ctx); err != nil {
		logger.Error("run the engine's jobs", "err", err)
	}
}

// repoNames are the owner/repo names of cfg's repos, in its order.
func repoNames(cfg config.Config) []string {
	names := make([]string, 0, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		names = append(names, repo.GitHub)
	}
	return names
}

// localWork is the runner's Work on this machine: its own clones of cfg's repos, whose origin is the gateway's copies
// at gatewayURL, with the configured clones only read for work an earlier version left, and worktrees and temporary
// folders under home. No agent's program, git or hook gets the GitHub tokens, the Jira access or the access of the MCP
// servers in cfg; those config.yaml gains later are hidden through its CurrentHiddenEnvs.
func localWork(home string, cfg config.Config, gatewayURL string, logger *slog.Logger) *runner.Work {
	clones := make([]runner.Clone, 0, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		clones = append(clones, runner.Clone{
			Repo: repo.GitHub, URL: gatewayURL + gateway.GitPrefix + repo.GitHub + ".git", Path: repo.Path,
		})
	}
	return &runner.Work{
		Home: home, Clones: clones, CodexCommand: cfg.CodexCommand,
		HiddenEnvs: slices.Concat(gateway.TokenEnvs(cfg.Identities), cfg.HiddenEnvs()),
		Logger:     logger, Now: time.Now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
}

// engineServer serves gatewayJobs under gatewayjobs.ProtocolPath and rest under every other path. rest's requests end
// with ctx, so open requests do not hold Shutdown until its timeout. The gateway's requests do not: it still carries
// out the engine's last calls after ctx ends, and a held request answered at once would be sent again at once.
func engineServer(ctx context.Context, gatewayJobs, rest http.Handler, logger *slog.Logger) *http.Server {
	mux := http.NewServeMux()
	mux.Handle(gatewayjobs.ProtocolPath, gatewayJobs)
	mux.Handle("/", endingWith(ctx, rest))
	return &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
}

// endingWith serves h with a request context that also ends when ctx does.
func endingWith(ctx context.Context, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCtx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		// AfterFunc runs cancel in its own goroutine, so a request that arrives after ctx ended could start live.
		if ctx.Err() != nil {
			cancel()
		}
		h.ServeHTTP(w, r.WithContext(reqCtx)) //nolint:contextcheck // reqCtx is r.Context() that also ends with ctx
	})
}
