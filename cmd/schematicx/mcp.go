package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/config"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gateway"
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
	env      []string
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
	return opts, true
}

// mcpAdd connects to the server opts describes, lists its tools and only then adds it to the home's config.yaml,
// printing the tools one per line. It returns 1, leaving config.yaml as it was, when anything fails.
func mcpAdd(opts mcpAddOptions, stdout, stderr io.Writer, logger *slog.Logger) int {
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
	if err := checkVariableNames(opts); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	server := config.MCPServer{Command: opts.command, Env: opts.env, URL: opts.url, TokenEnv: opts.tokenEnv}
	if err := config.CheckMCPServer(opts.name, server, cfg.Identities); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	tools, err := listTools(opts.name, server, cfg.Identities, logger)
	if err != nil {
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
	return 0
}

// checkVariableNames refuses a --env or --token-env that is not the name of a set variable, never repeating it.
func checkVariableNames(opts mcpAddOptions) error {
	check := func(flagName, value string) error {
		if _, set := os.LookupEnv(value); !variableName.MatchString(value) || !set {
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
	if opts.tokenEnv != "" {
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

// listTools connects to the server with every tool allowed and gives the names of its tools.
func listTools(name string, server config.MCPServer, ids map[string]config.Identity, logger *slog.Logger) (
	[]string, error,
) {
	ctx, cancel := context.WithTimeout(context.Background(), mcpAddTimeout)
	defer cancel()
	client, err := mcpclient.Connect(ctx, logger, []mcpclient.Server{{
		Name: name, Tools: []string{mcpclient.AllTools}, Command: server.Command, Env: server.Env, URL: server.URL,
		TokenEnv: server.TokenEnv, ConnectTimeout: mcpAddTimeout, CallTimeout: mcpAddTimeout,
	}}, gateway.TokenEnvs(ids)...)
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
