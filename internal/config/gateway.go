package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// GatewayFile is the name of the gateway's settings file in its folder.
const GatewayFile = "gateway.yaml"

// Defaults for the fields gateway.yaml may leave out.
const (
	DefaultGatewayListen   = "127.0.0.1:7244"
	DefaultGatewayTokenEnv = "GITHUB_TOKEN" //nolint:gosec // the name of a variable, not a token
)

// Gateway is the content of gateway.yaml: the settings of `schematicx gateway start`, which holds the GitHub keys.
type Gateway struct {
	// Engine is the engine's http or https address, whose board of gateway jobs the gateway takes from.
	Engine string
	// Listen is the address runners reach the gateway at.
	Listen string
	// TokenEnv names the environment variable holding the main GitHub token.
	TokenEnv string
	// Repos are the repositories, as owner/repo, the gateway keeps copies of and serves.
	Repos []string
	// MayMerge are the repositories, as owner/repo, whose pull requests the gateway merges; none by default.
	MayMerge []string
	// Identities are the GitHub identities the engine may post as, each with only a token_env.
	Identities map[string]Identity
	// IdentityOrder are the names of Identities in the order gateway.yaml writes them.
	IdentityOrder []string
	// Jira, when set, is the Jira site the gateway reads for the engine, with the variable holding its access.
	Jira *GatewayJira
}

// GatewayJira is the Jira site the gateway reads and the variable holding the access, sent as Basic authorization.
type GatewayJira struct {
	Site     string
	TokenEnv string
}

type fileGateway struct {
	Engine     string                  `yaml:"engine"`
	Listen     string                  `yaml:"listen"`
	TokenEnv   string                  `yaml:"token_env"`
	Repos      yaml.Node               `yaml:"repos"`
	MayMerge   yaml.Node               `yaml:"may_merge"`
	Identities map[string]fileIdentity `yaml:"identities"`
	Jira       *fileGatewayJira        `yaml:"jira"`
}

type fileGatewayJira struct {
	Site     string `yaml:"site"`
	TokenEnv string `yaml:"token_env"`
}

// LoadGateway reads <dir>/gateway.yaml, rejecting unknown keys. It wants an engine address and at least one repo, checks
// an optional jira block, fills
// DefaultGatewayListen and DefaultGatewayTokenEnv where listen and token_env are left out, and refuses an identity with
// a token_command: the gateway reads its keys only from environment variables. A missing file is fs.ErrNotExist.
func LoadGateway(dir string) (Gateway, error) {
	path := filepath.Join(dir, GatewayFile)
	data, err := os.ReadFile(path) //nolint:gosec // the gateway's folder comes from the operator's flags or variables
	if err != nil {
		return Gateway{}, fmt.Errorf("read gateway settings %s: %w", path, err)
	}
	g, err := parseGateway(data)
	if err != nil {
		return Gateway{}, fmt.Errorf("read gateway settings %s: %w", path, err)
	}
	return g, nil
}

func parseGateway(data []byte) (Gateway, error) {
	var f fileGateway
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Gateway{}, err
	}
	if err := checkEngineURL(f.Engine); err != nil {
		return Gateway{}, err
	}
	g := Gateway{Engine: strings.TrimSuffix(f.Engine, "/"), Listen: f.Listen, TokenEnv: f.TokenEnv}
	if g.Listen == "" {
		g.Listen = DefaultGatewayListen
	}
	if g.TokenEnv == "" {
		g.TokenEnv = DefaultGatewayTokenEnv
	}
	if strings.HasPrefix(g.TokenEnv, "SCHEMATICX_") {
		return Gateway{}, fmt.Errorf("token_env %s starts with SCHEMATICX_, kept for the program's own settings; "+
			"pick another variable", g.TokenEnv)
	}
	var err error
	if g.Repos, err = repoList(f.Repos, "repos"); err != nil {
		return Gateway{}, err
	}
	if len(g.Repos) == 0 {
		return Gateway{}, errors.New("repos names no repository; list each owner/repo the gateway serves")
	}
	if g.MayMerge, err = repoList(f.MayMerge, "may_merge"); err != nil {
		return Gateway{}, err
	}
	for _, repo := range g.MayMerge {
		if !slices.ContainsFunc(g.Repos, func(served string) bool { return strings.EqualFold(served, repo) }) {
			return Gateway{}, fmt.Errorf("may_merge names %s, which repos does not list", repo)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Identities)) {
		if f.Identities[name].TokenCommand.Kind != 0 {
			return Gateway{}, fmt.Errorf("identity %s has a token_command; the gateway reads keys only from "+
				"environment variables, so give its token_env", name)
		}
	}
	if g.Identities, err = identities(f.Identities); err != nil {
		return Gateway{}, err
	}
	if g.IdentityOrder, _, err = namedOrder(data); err != nil {
		return Gateway{}, err
	}
	if g.Jira, err = gatewayJira(f.Jira, g.TokenEnv); err != nil {
		return Gateway{}, err
	}
	return g, nil
}

// gatewayJira checks the jira block: a site as CheckJiraSite wants and a token_env, DefaultJiraTokenEnv when left out,
// that is neither the program's own nor the GitHub token's. Nil gives nil.
func gatewayJira(f *fileGatewayJira, gitHubTokenEnv string) (*GatewayJira, error) {
	if f == nil {
		return nil, nil
	}
	j := &GatewayJira{Site: strings.TrimSuffix(f.Site, "/"), TokenEnv: f.TokenEnv}
	if err := CheckJiraSite(j.Site); err != nil {
		return nil, err
	}
	if j.TokenEnv == "" {
		j.TokenEnv = DefaultJiraTokenEnv
	}
	switch {
	case strings.HasPrefix(j.TokenEnv, "SCHEMATICX_"):
		return nil, fmt.Errorf("jira's token_env %s starts with SCHEMATICX_, kept for the program's own settings; "+
			"pick another variable", j.TokenEnv)
	case j.TokenEnv == gitHubTokenEnv:
		return nil, fmt.Errorf("jira's token_env %s is the GitHub token's; give the Jira access its own variable",
			j.TokenEnv)
	}
	return j, nil
}

// checkEngineURL wants raw to be an http or https address with a host and no query or fragment, as paths are appended.
func checkEngineURL(raw string) error {
	if raw == "" {
		return errors.New("engine is missing; give the engine's http or https address")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return fmt.Errorf("engine %q is not an http or https address", raw)
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return fmt.Errorf("engine %q has a query or a fragment, which the engine's address cannot have", raw)
	}
	return nil
}

// repoList decodes the value of key as a list of owner/repo names, giving nil when the key is missing.
func repoList(node yaml.Node, key string) ([]string, error) {
	repos, err := stringList(node, key)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		owner, name, ok := strings.Cut(repo, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("%s holds %q, which is not an owner/repo", key, repo)
		}
	}
	return repos, nil
}
