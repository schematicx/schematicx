package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/schematicx/schematicx/internal/agentcli"
	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/runner"
)

// runnerHomeEnv names the runner's folder when runner start has no --dir.
const runnerHomeEnv = "SCHEMATICX_RUNNER_HOME"

type runnerOptions struct {
	dir string
	// gateway is the gateway's address, such as http://gateway:7244, the runner's one address for its work, its agents'
	// tools and its code.
	gateway   string
	name      string
	maxAgents int
	// dial opens every connection the runner and its relay make; nil dials directly.
	dial dialer
}

// parseRunnerStart reads runner start's flags, printing the usage on stderr and answering false when they are wrong.
func parseRunnerStart(args []string, stderr io.Writer) (runnerOptions, bool) {
	var opts runnerOptions
	flags := flag.NewFlagSet("runner start", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	flags.StringVar(&opts.dir, "dir", "",
		"the runner's folder (default $SCHEMATICX_RUNNER_HOME, then ~/.schematicx-runner)")
	flags.StringVar(&opts.gateway, "gateway", "", "the gateway's address, for work, tools and code")
	flags.StringVar(&opts.gateway, "engine", "", "an older name for --gateway")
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

// runnerStart takes the engine's jobs as a runner of its own. The first SIGINT or SIGTERM drains it: the running
// agents finish and no new run starts on it. A SIGINT after it stops the agents at once.
func runnerStart(opts runnerOptions, stderr io.Writer, logger *slog.Logger) int {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drain := make(chan struct{})
	go func() {
		select {
		case <-signals:
		case <-ctx.Done():
			return
		}
		logger.Info("stopping once the running agents finish; interrupt again to stop them now")
		close(drain)
		for {
			select {
			case sig := <-signals:
				// runner stop sends SIGTERM, which a second runner stop or a service manager may send again.
				if sig != os.Interrupt {
					logger.Info("already stopping once the running agents finish; interrupt to stop them now")
					continue
				}
				logger.Info("stopping the running agents")
				cancel()
			case <-ctx.Done():
			}
			return
		}
	}()
	return serveRunner(ctx, drain, opts, stderr, logger)
}

// serveRunner announces a runner of opts.maxAgents places to the engine through the gateway at opts.gateway and takes
// its jobs in the folder until ctx ends, or until its drain, which drain's closing starts, is over. It reads no config,
// definition or database: the engine names the repos, which are cloned into the folder from the relay, the runner's
// address for its agents, which passes their tools and git on to the gateway. It returns 1 when the key, the gateway or
// the folder is missing, the engine refuses the announcement, or it refuses the key during a drain.
func serveRunner(ctx context.Context, drain <-chan struct{}, opts runnerOptions, stderr io.Writer,
	logger *slog.Logger,
) int {
	key := os.Getenv(runnerKeyEnv)
	if key == "" {
		fmt.Fprintf(stderr, "runner start needs the engine's runner key in %s, which is empty or unset\n", runnerKeyEnv)
		return 1
	}
	gatewayAddress, err := gatewayURL(opts.gateway)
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
	lock := runnerLockPath(dir)
	unlock, err := lockFolder(lock, fmt.Sprintf("folder %s is already used by another schematicx runner", dir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer unlock()
	if err := os.WriteFile(lock, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		fmt.Fprintf(stderr, "write the runner's pid into %s: %v\n", lock, err)
		return 1
	}
	name := opts.name
	if name == "" {
		if name, err = os.Hostname(); err != nil {
			fmt.Fprintf(stderr, "read the host name for --name: %v\n", err)
			return 1
		}
	}
	work := &runner.Work{
		Home: dir, HiddenEnvs: []string{runnerKeyEnv, runnerHomeEnv, config.DefaultJiraTokenEnv},
		Logger: logger, Now: time.Now,
		Fetch:         gitremote.Git{}.Fetch,
		DefaultBranch: gitremote.Git{}.DefaultBranch,
	}
	// GitHub's keys, the Jira access's usual variable and the runner's own are left out before the scan, as from every
	// agent.
	agentEnv := agentcli.WithoutEnv(os.Environ(), append(slices.Clip(runner.GitHubKeyEnvs), work.HiddenEnvs...)...)
	work.HiddenEnvs = append(work.HiddenEnvs, hiddenFromAgents(agentEnv, key, gatewayAddress)...)
	jobs := runnerClient(gatewayAddress.String(), key, opts.dial, logger)
	local := &runner.Local{
		Jobs: jobs, Work: work, Holder: name, Places: opts.maxAgents, Logger: logger,
		Relay: &runner.Relay{Engine: gatewayAddress.String(), Dial: opts.dial, Logger: logger}, Drain: drain,
		KeyEnv: runnerKeyEnv,
	}
	if err := local.Run(ctx); errors.Is(err, runner.ErrWrongKey) {
		fmt.Fprintf(stderr, "the engine at %s refused the runner key in %s: %v\n", gatewayAddress.Host, runnerKeyEnv, err)
		return 1
	} else if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// runnerLockPath is the lock file of the runner's folder dir, which holds the pid of the runner on it.
func runnerLockPath(dir string) string { return filepath.Join(dir, ".runner.lock") }

// parseRunnerStop reads runner stop's flags, printing the usage on stderr and answering false when they are wrong.
func parseRunnerStop(args []string, stderr io.Writer) (dir string, ok bool) {
	flags := flag.NewFlagSet("runner stop", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	flags.StringVar(&dir, "dir", "", "the runner's folder (default $SCHEMATICX_RUNNER_HOME, then ~/.schematicx-runner)")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		if err == nil {
			fmt.Fprint(stderr, usage)
		}
		return "", false
	}
	return dir, true
}

// runnerStop sends SIGTERM to the runner on the folder dir, as a first Ctrl-C, and waits until it has let go of the
// folder's lock. It returns 1 when no runner holds the lock.
func runnerStop(dir string, stdout, stderr io.Writer) int {
	dir, err := runnerDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	noRunner := fmt.Sprintf("no schematicx runner runs on folder %s", dir)
	path := runnerLockPath(dir)
	f, err := os.Open(path) //nolint:gosec // the lock file sits in the folder the operator names
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(stderr, noRunner)
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "open lock %s: %v\n", path, err)
		return 1
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		fmt.Fprintln(stderr, noRunner)
		return 1
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		fmt.Fprintf(stderr, "lock %s: %v\n", path, err)
		return 1
	}
	data, err := io.ReadAll(f)
	if err != nil {
		fmt.Fprintf(stderr, "read the runner's pid from %s: %v\n", path, err)
		return 1
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		fmt.Fprintf(stderr, "%s holds no runner's pid but %q; is the runner still starting?\n", path, data)
		return 1
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		fmt.Fprintf(stderr, "stop the runner on folder %s (pid %d): %v\n", dir, pid, err)
		return 1
	}
	fmt.Fprintf(stdout, "stopping the runner on folder %s (pid %d) once its running agents finish\n", dir, pid)
	// Blocks until the runner's lock is released, which it is when the runner exits.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		fmt.Fprintf(stderr, "wait for the runner on folder %s to stop: %v\n", dir, err)
		return 1
	}
	fmt.Fprintf(stdout, "the runner on folder %s stopped\n", dir)
	return 0
}

// gatewayURL is --gateway's value as an http or https address without a trailing slash.
func gatewayURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("runner start needs the gateway's address in --gateway")
	}
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("--gateway %q is not an http or https address", raw)
	}
	// The protocol's paths are appended to the address, so they would land in a query or a fragment.
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("--gateway %q has a query or a fragment, which the gateway's address cannot have", raw)
	}
	return u, nil
}

// runnerDir is dir, else $SCHEMATICX_RUNNER_HOME, else ~/.schematicx-runner, made absolute, since git and the agents
// each use it from a working directory of their own.
func runnerDir(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv(runnerHomeEnv)
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the runner's folder: give --dir or set %s: %w", runnerHomeEnv, err)
		}
		dir = filepath.Join(home, ".schematicx-runner")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("find the runner's folder %s: %w", dir, err)
	}
	return abs, nil
}

// hiddenFromAgents are the names of environ's variables whose value holds key or names the gateway's address, which no
// agent's program, git or hook gets. The address is named by its host after "//" or a URL's userinfo, or, with a port,
// standing alone, so that a path or a list holding the host's name as a word, such as HOME=/srv/gateway, is kept.
func hiddenFromAgents(environ []string, key string, gateway *url.URL) []string {
	var names []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if ok && (strings.Contains(value, key) || isURLAt(value, gateway.Host) ||
			namesAddress(value, gateway.Host, gateway.Port() != "")) {
			names = append(names, name)
		}
	}
	return names
}

// isURLAt is whether value as a whole, a part of it split at whitespace or at quotes, braces, angle brackets or
// parentheses, or such a part split further at commas, at semicolons or at equals signs, is a URL at host, whatever its
// userinfo holds. Each further split is tried alone, so a password holding one of them still leaves a whole URL.
func isURLAt(value, host string) bool {
	parts := strings.FieldsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`"'{}<>()`, r) })
	candidates := append([]string{value}, parts...)
	for _, part := range parts {
		for _, sep := range []string{",", ";", "="} {
			candidates = append(candidates, strings.Split(part, sep)...)
		}
	}
	return slices.ContainsFunc(candidates, func(part string) bool {
		u, err := url.Parse(part)
		return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
	})
}

func namesAddress(value, host string, withPort bool) bool {
	value, host = strings.ToLower(value), strings.ToLower(host)
	for from := 0; ; {
		i := strings.Index(value[from:], host)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(host)
		standsAlone := start == 0 || !hostChar(value[start-1])
		if end == len(value) || !hostChar(value[end]) {
			afterURLStart := strings.HasSuffix(value[:start], "//") || afterUserinfo(value[:start])
			if afterURLStart || withPort && standsAlone {
				return true
			}
		}
		from = start + 1
	}
}

// afterUserinfo is whether before ends in a URL's "//user:pw@", so that a bare e-mail address at the host is kept.
func afterUserinfo(before string) bool {
	userinfo, ok := strings.CutSuffix(before, "@")
	if !ok {
		return false
	}
	i := strings.LastIndex(userinfo, "//")
	return i >= 0 && !strings.ContainsAny(userinfo[i+2:], "/?#@ ,;")
}

func hostChar(c byte) bool {
	return 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '.' || c == '-' || c == '_'
}
