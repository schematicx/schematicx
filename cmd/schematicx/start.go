package main

import (
	"context"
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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	agentrun "github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/factoryedit"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/runner"
	"github.com/schematicx/schematicx/internal/sqlite"
	"github.com/schematicx/schematicx/internal/workitem"
)

type startOptions struct {
	home string
	// githubURL is GitHub's API root; empty means github.DefaultBaseURL.
	githubURL string
	// githubTokens gives the GitHub token; nil means GITHUB_TOKEN, else `gh auth token`.
	githubTokens github.TokenSource
	// pollInterval is the time between GitHub polls; zero means workitem.DefaultPollInterval.
	pollInterval time.Duration
	// gitHubGitURL is the address the gateway reaches a configured repo at with git; nil means gitHubGitURL's, with
	// SCHEMATICX_GITHUB_GIT_ROOT as its root.
	gitHubGitURL func(repo config.Repo) string
}

const shutdownTimeout = 5 * time.Second

// lockServer takes the home's exclusive server lock until unlock or the process ends, so a second start on the same
// home cannot fail the first one's live runs or remove their worktrees.
func lockServer(home string) (unlock func(), err error) {
	path := filepath.Join(home, ".server.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the lock file sits in the home the operator names
	if err != nil {
		return nil, fmt.Errorf("open server lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("home %s is already served by another schematicx", home)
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
// taking factories by key; GitHub reads as ok until a poller's status is set.
func workItemsSettings(cfg config.Config, def *definition.Holder) httpapi.WorkItems {
	repos := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		repos = append(repos, r.GitHub)
	}
	return httpapi.WorkItems{
		Repos:         repos,
		TriggerLabels: func() (string, string) { return triggerLabels(*def.Current()) },
		GitHub:        func() httpapi.GitHubStatus { return httpapi.GitHubStatus{OK: true} },
		Definition:    def,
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

// newPoller polls the config's repositories for issues labelled for the definition's factories, reading GitHub with
// client. It trusts nobody until trustTokensLogin sets its Trust.
func newPoller(client *github.Client, opts startOptions, cfg config.Config, def *definition.Holder, s *sqlite.Store,
	logger *slog.Logger,
) *workitem.Poller {
	repos := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		repos = append(repos, r.GitHub)
	}
	return &workitem.Poller{
		Tracker:    github.IssueTracker{Client: client},
		Store:      s,
		Definition: def,
		Repos:      repos,
		Interval:   opts.pollInterval,
		Logger:     logger,
		Now:        time.Now,
		Zone:       cfg.ScheduleLocation(),
	}
}

// unknownLoginWarning is printed once at start when the token's login cannot be learned.
const unknownLoginWarning = "warning: could not learn the GitHub token's login; only trusted_logins are trusted"

// trustTokensLogin trusts the login of client's token, as client keeps it, and the listed logins. It reads the login
// once now and, when it is unknown, warns on stderr; while it stays unknown, only the listed logins are trusted.
func trustTokensLogin(ctx context.Context, client *github.Client, listed []string, stderr io.Writer,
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

// newGitHubClient reads GitHub with the token from opts, else GITHUB_TOKEN, else `gh auth token`.
func newGitHubClient(opts startOptions) *github.Client {
	return newGitHubClientWith(opts, mainTokens(opts))
}

// mainTokens gives the main token: opts', else GITHUB_TOKEN, else `gh auth token`.
func mainTokens(opts startOptions) github.TokenSource {
	if opts.githubTokens != nil {
		return opts.githubTokens
	}
	return github.EnvOrGH{LookupEnv: os.LookupEnv, GHToken: github.GHAuthToken("gh")}
}

// newGitHubClientWith reads GitHub at opts' address with the token from tokens.
func newGitHubClientWith(opts startOptions, tokens github.TokenSource) *github.Client {
	return &github.Client{BaseURL: opts.githubURL, HTTP: &http.Client{Timeout: 30 * time.Second}, Tokens: tokens}
}

// identityTokenEnvs are the token_env names of cfg's identities.
func identityTokenEnvs(cfg config.Config) []string {
	var names []string
	for _, identity := range cfg.Identities {
		if identity.TokenEnv != "" {
			names = append(names, identity.TokenEnv)
		}
	}
	return names
}

// identityClients reads GitHub as each identity of cfg, with the token from its token_env or its token_command, and
// reads each new token's login before posting with it, so an identity only ever posts as its first login.
func identityClients(opts startOptions, cfg config.Config) map[string]*github.Client {
	clients := make(map[string]*github.Client, len(cfg.Identities))
	for name, identity := range cfg.Identities {
		var tokens github.TokenSource
		switch {
		case identity.TokenEnv != "":
			tokens = github.EnvToken{Name: identity.TokenEnv, LookupEnv: os.LookupEnv}
		case len(identity.TokenCommand) > 0:
			tokens = &github.CommandToken{Argv: identity.TokenCommand}
		default:
			continue
		}
		client := newGitHubClientWith(opts, tokens)
		client.Identity = name
		clients[name] = client
	}
	return clients
}

func identityPosters(clients map[string]*github.Client) map[string]agentrun.Identity {
	posters := make(map[string]agentrun.Identity, len(clients))
	for name, client := range clients {
		posters[name] = client
	}
	return posters
}

// checkIdentityLogins reads each identity's login with read and refuses one GitHub refuses the token of, one that is
// mainLogin, and one shared by two identities, comparing logins without case: the engine tells an identity's posts
// apart by its login. A login that cannot be read is warned of on stderr and left for its client to read later;
// mainLogin "" is unknown. An identity whose new token is another login's counts with its first login. checked is
// whether every login was known. It returns ctx's error once ctx is done.
func checkIdentityLogins(ctx context.Context, mainLogin string, identities map[string]*github.Client,
	stderr io.Writer, logger *slog.Logger, read func(context.Context, *github.Client) (string, error),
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

// keptLogin is client's login as Login keeps it.
func keptLogin(ctx context.Context, client *github.Client) (string, error) { return client.Login(ctx) }

// freshLogin is client's login, read from GitHub again when the kept read named none.
func freshLogin(ctx context.Context, client *github.Client) (string, error) {
	if login, err := client.Login(ctx); login != "" {
		return login, err
	}
	client.CurrentLogin(ctx)
	return client.Login(ctx)
}

func identityNames(cfg config.Config) []string {
	return slices.Sorted(maps.Keys(cfg.Identities))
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

// serveHome serves until ctx is done, then shuts the server down and returns 0; listen opens the config's address.
func serveHome(ctx context.Context, opts startOptions, listen func(addr string) (net.Listener, error),
	stdout, stderr io.Writer, logger *slog.Logger,
) int {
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
	def, err := definition.NewHolder(cfg.Definition, servedRepos(cfg), identityNames(cfg), outsideReviewerNames(cfg),
		logger)
	if err != nil {
		printDefinitionError(stderr, cfg.Definition, err)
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
	// One client, so a 401 on any call makes the poller's trust read the token's login again.
	client := newGitHubClient(opts)
	identities := identityClients(opts, cfg)
	trust := &laterTrust{}
	// Set once every identity's login is read and none repeats the main login or another's; until then nothing is
	// posted as an identity, nobody starts work and no approval counts.
	var identitiesChecked atomic.Bool
	tracker := github.IssueTracker{Client: client}
	gw, gatewayURL, stopGateway, err := startGateway(ctx, home, cfg, opts, stderr, logger)
	if err != nil {
		_ = listener.Close()
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer stopGateway()
	work := localWork(home, cfg, gatewayURL, logger)
	for _, hook := range work.HooksLeftBehind(ctx) {
		fmt.Fprintf(stderr, "warning: %s does not run before pushes; only a pre-push hook under a core.hooksPath inside "+
			"the repo does\n", hook)
	}
	engine := &agentrun.Engine{
		Store: s, Definition: def, Work: work, Logger: logger, Now: time.Now,
		MaxWorking: cfg.MaxWorking, Events: events, Listen: listener.Addr().String(), DesignHosts: cfg.DesignHosts,
		Issues: tracker, Tickets: tracker, Labels: tracker, Pulls: client,
		Remote: gw, Trust: trust,
		MayMerge: cfg.MayMerge, Posters: identityPosters(identities),
		PostersChecked: identitiesChecked.Load, OutsideReviewers: cfg.OutsideReviewers,
		IdentityOrder: cfg.IdentityOrder, OutsideReviewerOrder: cfg.OutsideReviewerOrder,
	}
	if err := engine.Recover(ctx); err != nil {
		_ = listener.Close()
		fmt.Fprintln(stderr, err)
		return 1
	}
	poller := newPoller(client, opts, cfg, def, s, logger)
	poller.Created = events.Changed
	poller.Paused = func() bool {
		_, paused := engine.Paused()
		return paused
	}
	poller.Admit = engine.Admit
	poller.ProblemChanged = func() { events.Changed("") }
	poller.AfterPass = func(ctx context.Context) {
		if err := engine.CheckWaits(ctx); err != nil && ctx.Err() == nil {
			logger.Error("check waits", "err", err)
		}
	}
	workItems := workItemsSettings(cfg, def)
	workItems.Pulls = client
	workItems.Editor = factoryedit.New(cfg.Definition, servedRepos(cfg), identityNames(cfg), outsideReviewerNames(cfg), "",
		client)
	workItems.GitHub = func() httpapi.GitHubStatus { return httpapi.GitHubStatusOf(poller.Problem()) }
	server := &http.Server{
		Handler: httpapi.New(logger, s, events, listener.Addr().String(), cfg.SessionIdleDays, time.Now,
			workItems, engine, engine, engine),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		// Requests end with ctx, so open event streams do not hold Shutdown until its timeout.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	// Deferred first so it runs last: the poller's CheckWaits and the engine both start measures.
	defer engine.WaitMeasures()
	pollCtx, stopPolling := context.WithCancel(ctx)
	polled := make(chan struct{})
	refused := make(chan error, 1)
	go func() {
		defer close(polled)
		tokenTrust := trustTokensLogin(pollCtx, client, cfg.TrustedLogins, stderr, logger)
		mainLogin, _ := client.Login(pollCtx)
		checked, err := checkIdentityLogins(pollCtx, mainLogin, identities, stderr, logger, keptLogin)
		if err != nil {
			if pollCtx.Err() == nil {
				refused <- err
			}
			return
		}
		tokenTrust = tokenTrust.WithIdentities(slices.Collect(maps.Values(identities))...)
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
	defer func() {
		stopPolling()
		<-polled
	}()
	runCtx, stopRunning := context.WithCancel(ctx)
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		engine.Run(runCtx)
	}()
	defer func() {
		stopRunning()
		<-ran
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
		return 1
	case err := <-refused:
		fmt.Fprintln(stderr, err)
		code = 1
	case <-ctx.Done():
	}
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

// gitHubGitURL gives the address of a repo on GitHub for git, <root>/<owner>/<repo>.git from its owner/repo and never
// from its clone's origin, so the key goes to GitHub alone. root "" is https://github.com; another stands in for it,
// as the end-to-end tests' folder of bare repos does.
func gitHubGitURL(root string) func(repo config.Repo) string {
	if root == "" {
		root = "https://github.com"
	}
	return func(repo config.Repo) string { return strings.TrimSuffix(root, "/") + "/" + repo.GitHub + ".git" }
}

// startGateway makes the gateway, with its copies under <home>/gateway, the configured repos' places on GitHub as the
// only repos it serves and the main token as its key, and serves it on its own loopback listener until stop. It
// answers the listener's URL.
func startGateway(ctx context.Context, home string, cfg config.Config, opts startOptions, stderr io.Writer,
	logger *slog.Logger,
) (gw *gateway.Gateway, url string, stop func(), err error) {
	placeOf := opts.gitHubGitURL
	if placeOf == nil {
		placeOf = gitHubGitURL(os.Getenv("SCHEMATICX_GITHUB_GIT_ROOT"))
	}
	places := make(map[string]string, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		places[strings.ToLower(repo.GitHub)] = placeOf(repo)
	}
	key, err := mainTokens(opts).Token(ctx)
	if err != nil {
		logger.Info("read the main GitHub token for the gateway", "err", err)
		fmt.Fprintln(stderr, "warning: could not read the GitHub token; the gateway reaches GitHub without a key")
	}
	gw, err = gateway.New(gateway.Config{
		Dir: filepath.Join(home, "gateway"),
		URL: func(repo string) string { return places[strings.ToLower(repo)] },
		Key: key,
	})
	if err != nil {
		return nil, "", nil, err
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", nil, fmt.Errorf("listen for the gateway: %w", err)
	}
	server := &http.Server{
		Handler:           gw.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("serve the gateway", "err", err)
		}
	}()
	stop = func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
		}
		<-served
	}
	return gw, "http://" + listener.Addr().String(), stop, nil
}

// localWork is the runner's Work on this machine: its own clones of cfg's repos, whose origin is the gateway at
// gatewayURL, with the configured clones only read for work an earlier version left, and worktrees and temporary
// folders under home. No agent's program, git or hook gets the GitHub tokens.
func localWork(home string, cfg config.Config, gatewayURL string, logger *slog.Logger) *runner.Work {
	clones := make([]runner.Clone, 0, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		clones = append(clones, runner.Clone{Repo: repo.GitHub, URL: gatewayURL + "/" + repo.GitHub + ".git", Path: repo.Path})
	}
	return &runner.Work{
		Home: home, Clones: clones, CodexCommand: cfg.CodexCommand, HiddenEnvs: identityTokenEnvs(cfg),
		Logger: logger, Now: time.Now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
}
