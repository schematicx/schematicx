package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
)

// runnerHomeEnv names the runner's folder when runner start has no --dir.
const runnerHomeEnv = "SCHEMATICX_RUNNER_HOME"

type runnerOptions struct {
	dir string
	// engine is the engine's address, such as http://engine:8080.
	engine    string
	name      string
	maxAgents int
}

// parseRunnerStart reads runner start's flags, printing the usage on stderr and answering false when they are wrong.
func parseRunnerStart(args []string, stderr io.Writer) (runnerOptions, bool) {
	var opts runnerOptions
	flags := flag.NewFlagSet("runner start", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	flags.StringVar(&opts.dir, "dir", "",
		"the runner's folder (default $SCHEMATICX_RUNNER_HOME, then ~/.schematicx-runner)")
	flags.StringVar(&opts.engine, "engine", "", "the engine's address")
	flags.StringVar(&opts.name, "name", "", "the holder the runner takes jobs as (default the host name)")
	flags.IntVar(&opts.maxAgents, "max-agents", 1, "how many agents run at once")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 || opts.maxAgents < 1 {
		if err == nil {
			fmt.Fprint(stderr, usage)
		}
		return runnerOptions{}, false
	}
	return opts, true
}

// runnerStart takes the engine's jobs as a runner of its own until SIGINT or SIGTERM.
func runnerStart(opts runnerOptions, stderr io.Writer, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveRunner(ctx, opts, stderr, logger)
}

// serveRunner announces a runner of opts.maxAgents places to the engine at opts.engine and takes its jobs in the folder
// until ctx ends. It reads no config, definition or database: the engine names the repos, which are cloned into the
// folder from the relay, the runner's address for its agents. It returns 1 when the key, the engine or the folder is
// missing or the engine refuses the announcement.
func serveRunner(ctx context.Context, opts runnerOptions, stderr io.Writer, logger *slog.Logger) int {
	key := os.Getenv(runnerKeyEnv)
	if key == "" {
		fmt.Fprintf(stderr, "runner start needs the engine's runner key in %s, which is empty or unset\n", runnerKeyEnv)
		return 1
	}
	engine, err := engineURL(opts.engine)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	dir, err := runnerDir(opts.dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintf(stderr, "make the runner's folder %s: %v\n", dir, err)
		return 1
	}
	unlock, err := lockFolder(filepath.Join(dir, ".runner.lock"),
		fmt.Sprintf("folder %s is already used by another schematicx runner", dir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer unlock()
	name := opts.name
	if name == "" {
		if name, err = os.Hostname(); err != nil {
			fmt.Fprintf(stderr, "read the host name for --name: %v\n", err)
			return 1
		}
	}
	work := &runner.Work{
		Home: dir, HiddenEnvs: []string{runnerKeyEnv, runnerHomeEnv},
		Logger: logger, Now: time.Now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
	// GitHub's keys and the runner's own are left out before the scan, as from every agent.
	agentEnv := agentcli.WithoutEnv(os.Environ(), append(slices.Clip(runner.GitHubKeyEnvs), work.HiddenEnvs...)...)
	work.HiddenEnvs = append(work.HiddenEnvs, envsNaming(agentEnv, engine.Host)...)
	// The runner calls the engine directly, so neither its calls nor the key go through a proxy.
	direct := &http.Transport{
		DialContext:  (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns: 100, MaxIdleConnsPerHost: 100, IdleConnTimeout: 90 * time.Second,
	}
	jobs := &runner.Client{BaseURL: engine.String(), Key: key, HTTP: &http.Client{Transport: direct}, Logger: logger}
	local := &runner.Local{
		Jobs: jobs, Work: work, Holder: name, Places: opts.maxAgents, Logger: logger,
		Relay: &runner.Relay{Engine: engine.String(), Logger: logger},
	}
	if err := local.Run(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// engineURL is --engine's value as an http or https address without a trailing slash.
func engineURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("runner start needs the engine's address in --engine")
	}
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("--engine %q is not an http or https address", raw)
	}
	return u, nil
}

// runnerDir is dir, else $SCHEMATICX_RUNNER_HOME, else ~/.schematicx-runner.
func runnerDir(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	if env := os.Getenv(runnerHomeEnv); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the runner's folder: give --dir or set %s: %w", runnerHomeEnv, err)
	}
	return filepath.Join(home, ".schematicx-runner"), nil
}

// envsNaming are the names of environ's variables whose value names host, which no agent's program, git or hook gets.
func envsNaming(environ []string, host string) []string {
	var names []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if ok && strings.Contains(strings.ToLower(value), strings.ToLower(host)) {
			names = append(names, name)
		}
	}
	return names
}
