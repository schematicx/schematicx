package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
	"github.com/schematicx/schematicx/internal/mcpauth"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

// mcpAddTimeout limits connecting to the server and listing its tools.
var mcpAddTimeout = mcpclient.DefaultConnectTimeout

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type mcpAddOptions struct {
	home     string
	name     string
	url      string
	tokenEnv string
	// tokenEnvGiven tells an empty --token-env from none.
	tokenEnvGiven bool
	env           []string
	// command is what follows --, nil when no -- was given.
	command []string
}

// stringsFlag gathers every value of a flag given more than once.
type stringsFlag []string

func (f *stringsFlag) String() string { return strings.Join(*f, ",") }

func (f *stringsFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

// parseMCPAdd reads `<name> [flags] [-- <program> [args...]]`, returning false on a usage error.
func parseMCPAdd(args []string, stderr io.Writer) (mcpAddOptions, bool) {
	var opts mcpAddOptions
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, usage)
		return opts, false
	}
	opts.name = args[0]
	flagArgs := args[1:]
	if i := slices.Index(flagArgs, "--"); i >= 0 {
		opts.command = append([]string{}, flagArgs[i+1:]...)
		flagArgs = flagArgs[:i]
	}
	var env stringsFlag
	flags := flag.NewFlagSet("mcp add", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	flags.StringVar(&opts.home, "home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
	flags.StringVar(&opts.url, "url", "", "the address of a server reached over HTTP")
	flags.StringVar(&opts.tokenEnv, "token-env", "", "the variable holding the bearer token sent to --url")
	flags.Var(&env, "env", "a variable the program is given; may be repeated")
	if err := flags.Parse(flagArgs); err != nil || flags.NArg() > 0 {
		if err == nil {
			fmt.Fprint(stderr, usage)
		}
		return opts, false
	}
	opts.env = env
	flags.Visit(func(f *flag.Flag) { opts.tokenEnvGiven = opts.tokenEnvGiven || f.Name == "token-env" })
	return opts, true
}

// mcpAdd connects to the server opts describes, lists its tools and only then adds it to the home's config.yaml,
// printing the tools one per line. A server at a URL without --token-env that answers that it needs a sign-in is added
// without its tools, telling to run `schematicx mcp connect`. It returns 1, leaving config.yaml as it was, when
// anything else fails.
func mcpAdd(opts mcpAddOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
	configPath, cfg, err := loadHomeConfig(opts.home)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !factory.IsMCPServerName(opts.name) {
		fmt.Fprintf(stderr, "mcp server %s: a name holds only letters, digits and hyphens\n", opts.name)
		return 1
	}
	if _, taken := cfg.MCPServers[opts.name]; taken {
		fmt.Fprintf(stderr, "the name %s is taken: mcp_servers in %s already has it\n", opts.name, configPath)
		return 1
	}
	// Runs before any check whose message names the variable, as a pasted secret may stand where a name belongs.
	if err := checkVariableNames(opts, gatewayEnvs(cfg)); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	server := config.MCPServer{Command: opts.command, Env: opts.env, URL: opts.url, TokenEnv: opts.tokenEnv}
	if err := config.CheckMCPServer(opts.name, server, cfg.Identities); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	tools, err := listTools(opts.name, server, nil, gatewayEnvs(cfg), logger)
	signInNeeded := errors.Is(err, mcpclient.ErrSignInNeeded) && server.URL != "" && server.TokenEnv == ""
	if err != nil && !signInNeeded {
		// Only err.Error(): mcpclient keeps what a server said in ServerError.Detail, which may hold a secret.
		fmt.Fprintf(stderr, "could not connect to mcp server %s: %s\n", opts.name, err.Error())
		return 1
	}
	if err := config.AddMCPServer(configPath, opts.name, server); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, tool := range tools {
		fmt.Fprintln(stdout, tool)
	}
	if signInNeeded {
		fmt.Fprintf(stderr, "mcp server %s needs a sign-in, so its tools are not listed yet; with the engine "+
			"running, run schematicx mcp connect %s\n", opts.name, opts.name)
	}
	writeEngineEnvNote(stderr, opts.name, server)
	return 0
}

// writeEngineEnvNote tells what a running engine does with the server's variables when it was started without them.
func writeEngineEnvNote(stderr io.Writer, name string, server config.MCPServer) {
	if server.TokenEnv != "" {
		fmt.Fprintf(stderr, "a running engine reads %s from the environment it was started with; when it was unset "+
			"then, a run naming %s fails until the engine is restarted with it set\n", server.TokenEnv, name)
	}
	if len(server.Env) > 0 {
		fmt.Fprintf(stderr, "a running engine gives %s's program %s from the environment it was started with; a "+
			"variable unset then is left out, so the program starts without it until the engine is restarted with it "+
			"set\n", name, strings.Join(server.Env, ", "))
	}
}

// loadHomeConfig loads the config.yaml of the home flagHome or the default names, giving its path.
func loadHomeConfig(flagHome string) (string, config.Config, error) {
	home, err := resolveHome(flagHome)
	if err != nil {
		return "", config.Config{}, err
	}
	configPath := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "", config.Config{}, fmt.Errorf("home %s has no config.yaml; run `schematicx init` first", home)
	}
	return configPath, cfg, err
}

// parseMCPName reads `<name> [--home <dir>]` for the mcp subcommand sub, returning false on a usage error.
func parseMCPName(sub string, args []string, stderr io.Writer) (name, home string, ok bool) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, usage)
		return "", "", false
	}
	home, ok = parseMCPHome(sub, args[1:], stderr)
	return args[0], home, ok
}

// parseMCPHome reads `[--home <dir>]` for the mcp subcommand sub, returning false on a usage error.
func parseMCPHome(sub string, args []string, stderr io.Writer) (string, bool) {
	flags := flag.NewFlagSet("mcp "+sub, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	home := flags.String("home", "", "the home folder (default $SCHEMATICX_HOME, then ~/.schematicx)")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		if err == nil {
			fmt.Fprint(stderr, usage)
		}
		return "", false
	}
	return *home, true
}

// mcpList prints each MCP server of the home's config.yaml in name order: how it is reached, whether it answers and
// the stations of the definition that use it. A server at a URL without token_env also says whether it is signed in:
// it is when its stored access is used or renewed, and needs a sign-in without it or when renewal fails. Servers are
// reached one at a time, each within mcpAddTimeout.
func mcpList(flagHome string, stdout, stderr io.Writer, logger *slog.Logger) int {
	configPath, cfg, err := loadHomeConfig(flagHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	store := mcpauth.NewStore(filepath.Dir(configPath))
	def, defErr := definition.Read(cfg.Definition)
	if defErr != nil {
		fmt.Fprintf(stderr, "could not read the definition at %s: %v\n", cfg.Definition, defErr)
	}
	if len(cfg.MCPServers) == 0 {
		fmt.Fprintln(stdout, "config.yaml names no MCP server")
		return 0
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.MCPServers)) {
		server := cfg.MCPServers[name]
		reached := "url " + server.URL
		if server.URL == "" {
			reached = "program " + strings.Join(server.Command, " ")
		}
		fmt.Fprintf(stdout, "%s: %s\n", name, reached)
		signsIn := server.URL != "" && server.TokenEnv == ""
		var access mcpclient.Access
		if _, err := store.LoadFor(name, server.URL); signsIn && err == nil {
			access = store.Source(name, server.URL)
		}
		tools, err := listTools(name, server, access, gatewayEnvs(cfg), logger)
		if err != nil {
			// Only err.Error(): mcpclient keeps what a server said in ServerError.Detail, which may hold a secret.
			fmt.Fprintf(stdout, "  answers: no: %s\n", err.Error())
		} else {
			fmt.Fprintf(stdout, "  answers: yes, %d tools\n", len(tools))
		}
		switch {
		case !signsIn:
		case errors.Is(err, mcpclient.ErrSignInNeeded):
			fmt.Fprintf(stdout, "  sign-in: needed; run schematicx mcp connect %s\n", name)
		case access != nil && err == nil:
			fmt.Fprintln(stdout, "  sign-in: signed in")
		}
		stations := "the definition could not be read"
		if defErr == nil {
			stations = "no station"
			if users := definition.StationsUsingMCPServer(def, name); len(users) > 0 {
				stations = strings.Join(users, ", ")
			}
		}
		fmt.Fprintf(stdout, "  stations: %s\n", stations)
	}
	return 0
}

// mcpRemove deletes server name's signed-in access and then takes it out of the home's config.yaml, refusing a name it
// lacks, a server a station of the definition uses, and any server when the definition does not read. The access goes
// once the config edit is known to be allowed and before it is written, so that a failure to delete it leaves the
// server in config.yaml, where running mcp remove again finds it, and a refused edit keeps the access.
func mcpRemove(name, flagHome string, stdout, stderr io.Writer) int {
	configPath, cfg, err := loadHomeConfig(flagHome)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, ok := cfg.MCPServers[name]; !ok {
		fmt.Fprintf(stderr, "mcp_servers in %s has no server %s\n", configPath, name)
		return 1
	}
	def, err := definition.Read(cfg.Definition)
	if err != nil {
		fmt.Fprintf(stderr, "could not read the definition at %s, so whether a station uses mcp server %s is not "+
			"known; nothing was removed: %v\n", cfg.Definition, name, err)
		return 1
	}
	if users := definition.StationsUsingMCPServer(def, name); len(users) > 0 {
		fmt.Fprintf(stderr, "mcp server %s is used by the stations %s; take its tools out of their tools first\n",
			name, strings.Join(users, ", "))
		return 1
	}
	var accessErr error
	accessDeleted := false
	err = config.RemoveMCPServer(configPath, name, func() error {
		if accessErr = mcpauth.NewStore(filepath.Dir(configPath)).Remove(name); accessErr != nil {
			return accessErr
		}
		accessDeleted = true
		return nil
	})
	switch {
	case accessErr != nil:
		fmt.Fprintf(stderr, "the signed-in access of mcp server %s could not be deleted, so nothing was removed; "+
			"run mcp remove again once it can be: %v\n", name, accessErr)
		return 1
	case err != nil && accessDeleted:
		fmt.Fprintf(stderr, "the signed-in access of mcp server %s, if it had any, was deleted before writing config.yaml failed; "+
			"the server is still in config.yaml, so run mcp remove again to take it out: %v\n", name, err)
		return 1
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "removed mcp server %s\n", name)
	return 0
}

// checkVariableNames refuses a --env or --token-env that is not the name of a set variable, never repeating it. One
// holding a main GitHub token or named by gatewayEnvs is refused before any variable is read, since only the gateway
// reads those.
func checkVariableNames(opts mcpAddOptions, gatewayEnvs []string) error {
	check := func(flagName, value string) error {
		if mcpclient.HoldsGitHubToken(value, gatewayEnvs) {
			return fmt.Errorf("%s names a variable holding a GitHub token or the Jira access, which only the gateway "+
				"reads; leave it out", flagName)
		}
		if !variableName.MatchString(value) || !mcpclient.IsSet(value) {
			return fmt.Errorf("%s is not the name of a set environment variable; give a variable's name there, "+
				"not its value", flagName)
		}
		return nil
	}
	for i, v := range opts.env {
		if err := check("the "+ordinal(i+1)+" --env", v); err != nil {
			return err
		}
	}
	if opts.tokenEnvGiven {
		return check("--token-env", opts.tokenEnv)
	}
	return nil
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// gatewayEnvs are the variables only the gateway reads: those of the GitHub tokens and of cfg's Jira access.
func gatewayEnvs(cfg config.Config) []string {
	envs := gateway.TokenEnvs(cfg.Identities)
	if cfg.Jira != nil {
		envs = append(envs, cfg.Jira.TokenEnv)
	}
	return envs
}

// listTools connects to the server with every tool allowed, sending access's token when access is not nil, and gives
// the names of its tools.
func listTools(name string, server config.MCPServer, access mcpclient.Access, hidden []string,
	logger *slog.Logger,
) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), mcpAddTimeout)
	defer cancel()
	client, err := mcpclient.Connect(ctx, logger, []mcpclient.Server{{
		Name: name, Tools: []string{mcpclient.AllTools}, Command: server.Command, Env: server.Env, URL: server.URL,
		TokenEnv: server.TokenEnv, Access: access, ConnectTimeout: mcpAddTimeout, CallTimeout: mcpAddTimeout,
	}}, hidden...)
	if err != nil {
		return nil, err
	}
	tools, err := client.Tools(ctx)
	if closeErr := client.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names, nil
}
