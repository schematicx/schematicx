package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/gatewayjobs"
	"github.com/schematicx/schematicx/internal/httpapi"
	"github.com/schematicx/schematicx/internal/runner"
)

// gatewayHomeEnv names the gateway's folder when gateway start has no --dir.
const gatewayHomeEnv = "SCHEMATICX_GATEWAY_HOME"

// agentsMCPPrefix is where the engine serves the agents' MCP calls, which runners' relays send on to the gateway.
const agentsMCPPrefix = "/mcp/"

// gatewayDrain bounds, at a stop, the wait for the calls passed on to the engine to end, and then the one for the jobs
// under way: as long as one request to GitHub may take, so that a write still gives its own answer.
const gatewayDrain = 30 * time.Second

type gatewayOptions struct {
	dir string
	// gitHubURL is GitHub's API root; empty means github.DefaultBaseURL.
	gitHubURL string
	// gitHubGitURL is the address the gateway reaches a repo at with git; nil means gitHubGitURL's, with
	// SCHEMATICX_GITHUB_GIT_ROOT as its root.
	gitHubGitURL func(repo config.Repo) string
	// dial opens every connection to the engine; nil dials directly.
	dial dialer
}

// parseGatewayStart reads gateway start's flags, printing the usage on stderr and answering false when they are wrong.
func parseGatewayStart(args []string, stderr io.Writer) (gatewayOptions, bool) {
	var opts gatewayOptions
	flags := flag.NewFlagSet("gateway start", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	flags.StringVar(&opts.dir, "dir", "",
		"the gateway's folder (default $SCHEMATICX_GATEWAY_HOME, then ~/.schematicx-gateway)")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		if err == nil {
			fmt.Fprint(stderr, usage)
		}
		return gatewayOptions{}, false
	}
	return opts, true
}

// gatewayStart serves the gateway of the folder until SIGINT or SIGTERM.
func gatewayStart(opts gatewayOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listen := func(addr string) (net.Listener, error) {
		var lc net.ListenConfig
		return lc.Listen(ctx, "tcp", addr)
	}
	return serveGateway(ctx, opts, listen, stdout, stderr, logger)
}

// gatewayDir is dir, else $SCHEMATICX_GATEWAY_HOME, else ~/.schematicx-gateway, made absolute.
func gatewayDir(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv(gatewayHomeEnv)
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the gateway's folder: give --dir or set %s: %w", gatewayHomeEnv, err)
		}
		dir = filepath.Join(home, ".schematicx-gateway")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("find the gateway's folder %s: %w", dir, err)
	}
	return abs, nil
}

// gatewayFolderCopies are the gateway's copies of repos under <dir>/copies, with the repos' places on GitHub as the
// only repos it serves.
func gatewayFolderCopies(dir string, repos []string, opts gatewayOptions) gateway.CopiesConfig {
	placeOf := opts.gitHubGitURL
	if placeOf == nil {
		placeOf = gitHubGitURL(os.Getenv("SCHEMATICX_GITHUB_GIT_ROOT"))
	}
	places := make(map[string]string, len(repos))
	for _, repo := range repos {
		places[strings.ToLower(repo)] = placeOf(config.Repo{GitHub: repo})
	}
	return gateway.CopiesConfig{
		Dir: filepath.Join(dir, "copies"),
		URL: func(repo string) string { return places[strings.ToLower(repo)] },
	}
}

// serveGateway serves the gateway of opts' folder until ctx is done: it takes the jobs of the engine gateway.yaml
// names with the key in SCHEMATICX_RUNNER_KEY, announcing its settings first, and serves runners on its listen address,
// which it prints: its copies of the repos, and the runner API and the agents' MCP calls passed on to the engine. It
// returns 2 when gateway.yaml is invalid, and 1 when the key, the folder or gateway.yaml is missing or anything else
// fails before serving or the engine refuses the key.
func serveGateway(ctx context.Context, opts gatewayOptions, listen func(addr string) (net.Listener, error),
	stdout, stderr io.Writer, logger *slog.Logger,
) int {
	key := os.Getenv(runnerKeyEnv)
	if key == "" {
		fmt.Fprintf(stderr, "gateway start needs the engine's key in %s, which is empty or unset\n", runnerKeyEnv)
		return 1
	}
	dir, err := gatewayDir(opts.dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	settings, err := config.LoadGateway(dir)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "folder %s has no %s; write one with the engine's address and the repos the gateway "+
			"serves\n", dir, config.GatewayFile)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	engine, err := url.Parse(settings.Engine)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	unlock, err := lockFolder(filepath.Join(dir, ".gateway.lock"),
		fmt.Sprintf("folder %s is already used by another schematicx gateway", dir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer unlock()
	tokens := gateway.Tokens{GitHubURL: opts.gitHubURL, MainEnv: settings.TokenEnv}
	if settings.Jira != nil {
		tokens.JiraSite, tokens.JiraEnv = settings.Jira.Site, settings.Jira.TokenEnv
	}
	gw, err := gateway.New(tokens, gateway.Settings{
		Identities: settings.Identities, IdentityOrder: settings.IdentityOrder, MayMerge: settings.MayMerge,
		Repos: settings.Repos, EngineKey: key, JobGrace: gatewayDrain,
	}, gatewayFolderCopies(dir, settings.Repos, opts), logger)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := gw.Copies().DropRunRefs(ctx); err != nil {
		fmt.Fprintf(stderr, "start the gateway: %v\n", err)
		return 1
	}
	listener, err := listen(settings.Listen)
	if err != nil {
		fmt.Fprintf(stderr, "listen on %s: %v\n", settings.Listen, err)
		return 1
	}
	direct := directTransport(opts.dial)
	mux := http.NewServeMux()
	mux.Handle(gateway.GitPrefix, gw)
	gate := &httpapi.Gate{Long: httpapi.LongCall}
	mux.Handle("/", gate.Wrap(gateway.PassThrough(engine, []string{runner.ProtocolPath, agentsMCPPrefix}, direct, logger)))
	unused := newConns{conns: map[net.Conn]struct{}{}}
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		// Shutdown bounds its wait, so a fetch or hand-in under way at the signal runs to its end.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
		ConnState:   unused.track,
	}
	server.RegisterOnShutdown(unused.closeAll)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	// Not ended by ctx: a call let in before the stop may still need jobs carried out for its own answer.
	pullCtx, stopPulling := context.WithCancel(context.WithoutCancel(ctx))
	defer stopPulling()
	pulled := make(chan error, 1)
	go func() {
		pulled <- gw.Pull(pullCtx, &gatewayjobs.Taker{
			BaseURL: settings.Engine, Key: key, HTTP: &http.Client{Transport: direct}, Logger: logger,
		})
	}()
	fmt.Fprintln(stdout, "http://"+listener.Addr().String())
	var pullErr error
	pullEnded := false
	select {
	case err := <-served:
		fmt.Fprintf(stderr, "serve on %s: %v\n", listener.Addr(), err)
		stopPulling()
		if err := <-pulled; err != nil {
			fmt.Fprintln(stderr, err)
		}
		return 1
	case pullErr = <-pulled:
		pullEnded = true
	case <-ctx.Done():
	}
	drainCtx, drained := context.WithTimeout(context.WithoutCancel(ctx), gatewayDrain)
	gate.Close(drainCtx)
	drained()
	stopPulling()
	if !pullEnded {
		pullErr = <-pulled
	}
	code := 0
	if errors.Is(pullErr, gatewayjobs.ErrWrongKey) {
		fmt.Fprintf(stderr, "the engine at %s refused the key in %s: %v\n", settings.Engine, runnerKeyEnv, pullErr)
		code = 1
	} else if pullErr != nil {
		fmt.Fprintln(stderr, pullErr)
		code = 1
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
