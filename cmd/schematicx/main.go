// Command schematicx runs factories of agents over GitHub work items.
package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

const usage = `usage: schematicx <command> [arguments]

commands:
  check [--home <dir> [--gateway <dir>]] [<folder>]
                     read a definition folder, or every folder under examples/, and print the next three runs
                     of each schedule; with --home, in the config's schedule_zone (else UTC), refusing
                     starts_on repos the config does not serve and identities it does not name; --gateway is
                     the folder of the gateway of a home engine start serves, whose gateway.yaml names them
  init [--home <dir>] [--repo <path>] [--github <owner/repo>] [--example <name> | --definition <path>]
       [--yes] [--force]
                     create the home with config.yaml, the database and the definition folder,
                     copying an example definition or pointing at an existing one; without --yes,
                     ask on stdin for each value no flag gave
  start [--home <dir>]
                     serve the client and the API on the config's listen address, printing only that address,
                     until interrupted
  engine start [--home <dir>]
                     serve as start does but run no runner or gateway of its own: wait for a gateway to take its
                     jobs and announce its identities, may_merge and repos, answering the runner API and the
                     gateway only with the key in SCHEMATICX_RUNNER_KEY, which must be set
  gateway start [--dir <folder>]
                     hold the GitHub keys for the engine gateway.yaml in --dir (default $SCHEMATICX_GATEWAY_HOME,
                     then ~/.schematicx-gateway) names: take its jobs with the key in SCHEMATICX_RUNNER_KEY, keep
                     copies of the repos, and serve runners the copies and the engine's runner API and MCP calls
                     on gateway.yaml's listen address, printing only that address, until interrupted
  runner start [--dir <folder>] --gateway <url> [--name <holder>] [--max-agents <n>]
                     take the jobs of the engine through the gateway at --gateway (--engine is an older name for
                     it) with the key in SCHEMATICX_RUNNER_KEY, running up to --max-agents agents (default 1) as
                     --name (default the host name) in --dir (default $SCHEMATICX_RUNNER_HOME, then
                     ~/.schematicx-runner); interrupted, it lets the running agents finish and starts no new run,
                     and interrupted again, stops them
  runner stop [--dir <folder>]
                     stop the runner on --dir as one interrupt does, waiting until it exits
  mcp add <name> [--home <dir>] --url <url> [--token-env <VAR>]
  mcp add <name> [--home <dir>] [--env <VAR>]... -- <program> [args...]
                     connect to an MCP server and list its tools, then add it to config.yaml's mcp_servers,
                     keeping the file's comments and other settings; --env and --token-env name variables
  mcp list [--home <dir>]
                     print each MCP server of config.yaml, whether it answers and the stations that use it
  mcp remove <name> [--home <dir>]
                     take an MCP server no station uses out of config.yaml, keeping the rest of the file
  mcp connect <name> [--home <dir>]
                     sign in to an MCP server at a url through the browser, which comes back to the running
                     engine, and keep the access in the home; stations using it act as whoever signed in
  token reset [--home <dir>]
                     make a new access token, print it once and end every session
  version
                     print the release tag and commit this program was built from, or that it was built from source
`

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, logger))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, logger *slog.Logger) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "check":
		opts := checkOptions{now: time.Now}
		flags := flag.NewFlagSet("check", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		flags.StringVar(&opts.home, "home", "", "a home whose config.yaml gives schedule_zone and the served repos")
		flags.StringVar(&opts.gateway, "gateway", "", "the folder of the home's gateway, whose gateway.yaml names identities")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 1 || opts.gateway != "" && opts.home == "" {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return check(opts, flags.Args(), stdout, stderr, logger)
	case "init":
		var opts initOptions
		flags := flag.NewFlagSet("init", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		flags.StringVar(&opts.home, "home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
		flags.StringVar(&opts.repo, "repo", "", "local path to a clone of the repository (default the working directory)")
		flags.StringVar(&opts.github, "github", "", "the GitHub repository as owner/repo")
		flags.BoolVar(&opts.yes, "yes", false, "answer yes to every question")
		flags.StringVar(&opts.example, "example", "", "copy this built-in example into the home's definition folder")
		flags.StringVar(&opts.definition, "definition", "", "use the definition in this folder instead of copying one")
		flags.BoolVar(&opts.force, "force", false, "redo an existing home: rewrite config.yaml and replace the access token")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return initHome(opts, stdin, stdout, stderr, logger)
	case "start":
		var opts startOptions
		flags := flag.NewFlagSet("start", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		flags.StringVar(&opts.home, "home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return start(opts, stdout, stderr, logger)
	case "engine":
		if len(args) < 2 || args[1] != "start" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		opts := startOptions{engineOnly: true}
		flags := flag.NewFlagSet("engine start", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		flags.StringVar(&opts.home, "home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() > 0 {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return start(opts, stdout, stderr, logger)
	case "gateway":
		if len(args) < 2 || args[1] != "start" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		opts, ok := parseGatewayStart(args[2:], stderr)
		if !ok {
			return 2
		}
		return gatewayStart(opts, stdout, stderr, logger)
	case "runner":
		if len(args) < 2 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		switch args[1] {
		case "start":
			opts, ok := parseRunnerStart(args[2:], stderr)
			if !ok {
				return 2
			}
			return runnerStart(opts, stderr, logger)
		case "stop":
			dir, ok := parseRunnerStop(args[2:], stderr)
			if !ok {
				return 2
			}
			return runnerStop(dir, stdout, stderr)
		}
		fmt.Fprint(stderr, usage)
		return 2
	case "mcp":
		if len(args) < 2 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		switch args[1] {
		case "add":
			opts, ok := parseMCPAdd(args[2:], stderr)
			if !ok {
				return 2
			}
			return mcpAdd(opts, stdout, stderr, logger)
		case "list":
			home, ok := parseMCPHome("list", args[2:], stderr)
			if !ok {
				return 2
			}
			return mcpList(home, stdout, stderr, logger)
		case "remove":
			name, home, ok := parseMCPName("remove", args[2:], stderr)
			if !ok {
				return 2
			}
			return mcpRemove(name, home, stdout, stderr)
		case "connect":
			name, home, ok := parseMCPName("connect", args[2:], stderr)
			if !ok {
				return 2
			}
			return mcpConnect(name, home, stdout, stderr)
		}
		fmt.Fprint(stderr, usage)
		return 2
	case "token":
		if len(args) < 2 || args[1] != "reset" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		flags := flag.NewFlagSet("token reset", flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.Usage = func() { fmt.Fprint(stderr, usage) }
		home := flags.String("home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() > 0 {
			if err == nil {
				fmt.Fprint(stderr, usage)
			}
			return 2
		}
		return tokenReset(*home, stdout, stderr, logger)
	case "version":
		if len(args) > 1 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		return printVersion(stdout)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
}
