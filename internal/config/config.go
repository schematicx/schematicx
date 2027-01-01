// Package config reads and writes the home's config.yaml: the repositories to work on, the definition folder, the
// address to listen on, how long sessions last, how many agents run at once, the hosts fetch_design may download
// design files from (design_hosts) and the GitHub logins, besides the token's own, whose labels start work
// (trusted_logins), the repositories whose pull requests the factory may merge (may_merge), the zone schedules run
// in (schedule_zone), the GitHub identities stations may post as (identities), the reviewers outside the factory
// whose approvals an exit may require (outside_reviewers) and the MCP servers stations' tools may come from
// (mcp_servers).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/mcpclient"
)

// Defaults for the fields a config file may leave out.
const (
	DefaultListen          = "127.0.0.1:7243"
	DefaultSessionIdleDays = 90
	DefaultMaxWorking      = 2
	// RemoteSessionIdleDays is the session default for any other listen address, which more than this machine may reach.
	RemoteSessionIdleDays = 7
	DefaultScheduleZone   = "UTC"
)

// Config is the content of config.yaml.
type Config struct {
	Repos           []Repo `yaml:"repos"`
	Definition      string `yaml:"definition"`
	Listen          string `yaml:"listen"`
	SessionIdleDays int    `yaml:"session_idle_days"`
	MaxWorking      int    `yaml:"max_working"`
	// DesignHosts are the hosts fetch_design may download design files from, matched case-insensitively.
	DesignHosts []string `yaml:"design_hosts,omitempty"`
	// TrustedLogins are the GitHub logins, besides the token's own, whose labels start work, matched case-insensitively.
	TrustedLogins []string `yaml:"trusted_logins,omitempty"`
	// MayMerge are the repositories, as owner/repo, whose pull requests the factory may merge itself; none by default.
	MayMerge []string `yaml:"may_merge,omitempty"`
	// CodexCommand is the codex program a codex station runs, empty for codex on PATH.
	CodexCommand string `yaml:"codex_command,omitempty"`
	// ScheduleZone is the IANA zone every starts_on schedule of the server runs in; DefaultScheduleZone when left out.
	ScheduleZone string `yaml:"schedule_zone,omitempty"`
	// Identities are the GitHub identities a station's posts_as may name, by name.
	Identities map[string]Identity `yaml:"identities,omitempty"`
	// OutsideReviewers are the reviewers outside the factory, such as CodeRabbit, whose approval on GitHub an exit's
	// requires may name, each a GitHub login by name. No name is both an identity and an outside reviewer, nor person.
	OutsideReviewers map[string]string `yaml:"outside_reviewers,omitempty"`
	// MCPServers are the MCP servers a station's tools may name as <server>/<tool>, by name.
	MCPServers map[string]MCPServer `yaml:"mcp_servers,omitempty"`
	// Jira, when set, is the Jira site whose labelled tickets of its projects start work too; nil polls no Jira.
	Jira *Jira `yaml:"jira,omitempty"`
	// IdentityOrder are the names of Identities in the order config.yaml writes them.
	IdentityOrder []string `yaml:"-"`
	// OutsideReviewerOrder are the names of OutsideReviewers in the order config.yaml writes them.
	OutsideReviewerOrder []string `yaml:"-"`
}

// DefaultJiraTokenEnv names the variable holding the Jira access where a jira block leaves token_env out.
const DefaultJiraTokenEnv = "JIRA_AUTHORIZATION" //nolint:gosec // the name of a variable, not an access

// Jira is a Jira Cloud site the factory reads tickets from: a ticket of a listed project, labelled by a trusted
// account, starts work in the repo its project names.
type Jira struct {
	// Site is the site's https address, such as https://example.atlassian.net.
	Site string `yaml:"site"`
	// TokenEnv names the variable holding the access, sent as Basic authorization, of the gateway `schematicx start`
	// runs; DefaultJiraTokenEnv when left out. A gateway of its own reads its gateway.yaml's instead.
	TokenEnv string `yaml:"token_env,omitempty"`
	// Projects are the projects polled, each with the repo its work is done in.
	Projects []JiraProject `yaml:"projects"`
	// TrustedAccountIDs are the accountIds whose labels start work; the access's own account never does.
	TrustedAccountIDs []string `yaml:"trusted_account_ids,omitempty"`
}

// JiraProject is a Jira project polled, by its key, and the repo, as owner/repo of repos, its work is done in.
type JiraProject struct {
	Key  string `yaml:"key"`
	Repo string `yaml:"repo"`
	// Statuses is, per station key, the name of the status, as Jira shows it, a ticket goes to when its work item
	// arrives at that station; end counts only once the work was merged. A station not in it moves no ticket.
	Statuses map[string]string `yaml:"statuses,omitempty"`
	// SubtaskStatuses names the statuses a sub-task goes to when its part is merged or skipped; a sub-task whose status
	// is not named stays where it is.
	SubtaskStatuses SubtaskStatuses `yaml:"subtask_statuses,omitempty"`
}

// SubtaskStatuses is the names, as Jira shows them, of the statuses a project's sub-tasks go to.
type SubtaskStatuses struct {
	// Done is the status of a sub-task whose part was merged, and Dropped of one whose part was skipped.
	Done    string `yaml:"done,omitempty"`
	Dropped string `yaml:"dropped,omitempty"`
}

// PersonName is the name requires gives the person, so no identity or outside reviewer may take it.
const PersonName = "person"

// Identity is a GitHub identity the factory may post as, holding exactly one of its two token sources.
type Identity struct {
	// TokenEnv names the environment variable holding the identity's token.
	TokenEnv string `yaml:"token_env,omitempty"`
	// TokenCommand is a program and its arguments whose output is the identity's token.
	TokenCommand []string `yaml:"token_command,omitempty"`
}

// MCPServer is how an MCP server is reached: a program to start, or the address of a server already running. It
// holds the names of environment variables, never their values, so config.yaml holds no secret.
type MCPServer struct {
	// Command is the program and its arguments to start, speaking MCP on its standard input and output.
	Command []string `yaml:"command,omitempty"`
	// Env names the environment variables Command is given.
	Env []string `yaml:"env,omitempty"`
	// URL is the address of a server reached over HTTP.
	URL string `yaml:"url,omitempty"`
	// TokenEnv names the environment variable holding the bearer token sent to URL.
	TokenEnv string `yaml:"token_env,omitempty"`
}

// SharedEnv are the proxy and certificate variables a server's program may need besides mcpclient.StartEnv. They are
// not a server's access: a server naming one in env gets it, and agents keep it, so it is never hidden from them.
var SharedEnv = []string{
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy", "ALL_PROXY", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE",
}

// AccessEnv names the variables holding the server's access: its env and token_env, without SharedEnv.
func (s MCPServer) AccessEnv() []string {
	var envs []string
	for _, v := range append(slices.Clone(s.Env), s.TokenEnv) {
		if v != "" && !slices.Contains(SharedEnv, v) {
			envs = append(envs, v)
		}
	}
	return envs
}

// HiddenEnvs are the variables no agent's program gets: the identities' token_env, every MCP server's access and the
// Jira access.
func (c Config) HiddenEnvs() []string {
	var envs []string
	for _, identity := range c.Identities {
		if identity.TokenEnv != "" {
			envs = append(envs, identity.TokenEnv)
		}
	}
	for _, s := range c.MCPServers {
		envs = append(envs, s.AccessEnv()...)
	}
	if c.Jira != nil {
		envs = append(envs, c.Jira.TokenEnv)
	}
	return envs
}

// ScheduleLocation is the zone named by ScheduleZone, UTC when it is empty or names no zone.
func (c Config) ScheduleLocation() *time.Location {
	if c.ScheduleZone == "" {
		return time.UTC
	}
	zone, err := time.LoadLocation(c.ScheduleZone)
	if err != nil {
		return time.UTC
	}
	return zone
}

// Repo is one repository: a local clone and the GitHub repository it belongs to, as owner/repo.
type Repo struct {
	Path   string `yaml:"path"`
	GitHub string `yaml:"github"`
}

// Write writes c to path as YAML, readable only by the owner. It writes a temporary file beside path and renames it
// into place, so path never holds a partial config, and removes the temporary file when it fails.
func Write(path string, c Config) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode config %s: %w", path, err)
	}
	if err := writeAtomically(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// writeAtomically puts data at path with the permissions perm by renaming a temporary file beside it into place.
func writeAtomically(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}
	if err := writeAndClose(tmp, data); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// writeAndClose syncs before closing so a crash after the rename cannot leave an empty file at the final path.
func writeAndClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}

// fileConfig is Config as decoded from the file, keeping the numbers raw so a missing key differs from 0.
type fileConfig struct {
	Repos            []Repo                   `yaml:"repos"`
	Definition       string                   `yaml:"definition"`
	Listen           string                   `yaml:"listen"`
	SessionIdleDays  yaml.Node                `yaml:"session_idle_days"`
	MaxWorking       yaml.Node                `yaml:"max_working"`
	DesignHosts      []string                 `yaml:"design_hosts"`
	TrustedLogins    yaml.Node                `yaml:"trusted_logins"`
	MayMerge         yaml.Node                `yaml:"may_merge"`
	CodexCommand     string                   `yaml:"codex_command"`
	ScheduleZone     string                   `yaml:"schedule_zone"`
	Identities       map[string]fileIdentity  `yaml:"identities"`
	OutsideReviewers map[string]string        `yaml:"outside_reviewers"`
	MCPServers       map[string]fileMCPServer `yaml:"mcp_servers"`
	Jira             *fileJira                `yaml:"jira"`
}

// fileJira is Jira as decoded from the file, keeping its lists raw so a list differs from a single value.
type fileJira struct {
	Site              string    `yaml:"site"`
	TokenEnv          string    `yaml:"token_env"`
	Projects          yaml.Node `yaml:"projects"`
	TrustedAccountIDs yaml.Node `yaml:"trusted_account_ids"`
}

// fileMCPServer is MCPServer as decoded from the file, keeping command and env raw so an empty list differs from none.
type fileMCPServer struct {
	Command  yaml.Node `yaml:"command"`
	Env      yaml.Node `yaml:"env"`
	URL      string    `yaml:"url"`
	TokenEnv string    `yaml:"token_env"`
}

// fileIdentity is Identity as decoded from the file, keeping token_command raw so an empty list differs from none.
type fileIdentity struct {
	TokenEnv     string    `yaml:"token_env"`
	TokenCommand yaml.Node `yaml:"token_command"`
}

// Load reads the config at path, rejecting unknown keys. It fills DefaultListen where listen is left out, and where
// session_idle_days is left out fills DefaultSessionIdleDays for DefaultListen and RemoteSessionIdleDays otherwise. A
// session_idle_days that is not a whole number of at least 1 is an error. It fills DefaultMaxWorking where max_working
// is left out, and a max_working that is not a whole number of at least 1 is an error. It fills DefaultScheduleZone
// where schedule_zone is left out, and a schedule_zone that time.LoadLocation cannot load is an error.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the config path comes from the operator's home or flags
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	return c, nil
}

// parse reads a config from data with Load's rules.
func parse(data []byte) (Config, error) {
	var f fileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, err
	}
	c := Config{
		Repos: f.Repos, Definition: f.Definition, Listen: f.Listen, DesignHosts: f.DesignHosts,
		CodexCommand: f.CodexCommand,
	}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	days, err := sessionIdleDays(f.SessionIdleDays, c.Listen)
	if err != nil {
		return Config{}, err
	}
	c.SessionIdleDays = days
	c.MaxWorking, err = positiveInt(f.MaxWorking, "max_working", DefaultMaxWorking)
	if err != nil {
		return Config{}, err
	}
	c.TrustedLogins, err = stringList(f.TrustedLogins, "trusted_logins")
	if err != nil {
		return Config{}, err
	}
	c.MayMerge, err = stringList(f.MayMerge, "may_merge")
	if err != nil {
		return Config{}, err
	}
	c.ScheduleZone = f.ScheduleZone
	if c.ScheduleZone == "" {
		c.ScheduleZone = DefaultScheduleZone
	}
	if _, err := time.LoadLocation(c.ScheduleZone); err != nil {
		return Config{}, fmt.Errorf("schedule_zone %q is not an IANA time zone: %w", c.ScheduleZone, err)
	}
	c.Identities, err = identities(f.Identities)
	if err != nil {
		return Config{}, err
	}
	c.OutsideReviewers, err = outsideReviewers(f.OutsideReviewers, c.Identities)
	if err != nil {
		return Config{}, err
	}
	c.MCPServers, err = mcpServers(f.MCPServers, c.Identities)
	if err != nil {
		return Config{}, err
	}
	c.Jira, err = jiraSettings(f.Jira, c.Repos)
	if err != nil {
		return Config{}, err
	}
	if c.Jira != nil {
		if err := checkJiraAccessIsNotGitHubs(c.Jira.TokenEnv, "", c.Identities); err != nil {
			return Config{}, err
		}
	}
	if err := checkJiraAccessIsItsOwn(c); err != nil {
		return Config{}, err
	}
	c.IdentityOrder, c.OutsideReviewerOrder, err = namedOrder(data)
	if err != nil {
		return Config{}, err
	}
	return c, nil
}

// jiraKeyPattern is a Jira project's key: a capital letter, then capitals, digits or underscores.
var jiraKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// jiraSettings checks the jira block: an https site (http for a loopback host), token_env defaulted, at least one
// project, each project key once and each naming a repo of repos, and each trusted account once. Nil gives nil.
func jiraSettings(f *fileJira, repos []Repo) (*Jira, error) {
	if f == nil {
		return nil, nil
	}
	j := &Jira{Site: strings.TrimSuffix(f.Site, "/"), TokenEnv: f.TokenEnv}
	if err := CheckJiraSite(j.Site); err != nil {
		return nil, err
	}
	if j.TokenEnv == "" {
		j.TokenEnv = DefaultJiraTokenEnv
	}
	if strings.HasPrefix(j.TokenEnv, "SCHEMATICX_") {
		return nil, fmt.Errorf("jira's token_env %s starts with SCHEMATICX_, kept for the program's own settings; "+
			"pick another variable", j.TokenEnv)
	}
	if f.Projects.Kind != 0 && f.Projects.Kind != yaml.SequenceNode {
		return nil, errors.New("jira's projects is not a list")
	}
	var projects []fileJiraProject
	if err := f.Projects.Decode(&projects); err != nil && f.Projects.Kind != 0 {
		return nil, fmt.Errorf("jira's projects: %w", err)
	}
	for _, p := range projects {
		statuses, err := jiraStatuses(p)
		if err != nil {
			return nil, err
		}
		subtaskStatuses, err := jiraSubtaskStatuses(p)
		if err != nil {
			return nil, err
		}
		j.Projects = append(j.Projects, JiraProject{
			Key: p.Key, Repo: p.Repo, Statuses: statuses, SubtaskStatuses: subtaskStatuses,
		})
	}
	if len(j.Projects) == 0 {
		return nil, errors.New("jira names no project; list each project's key and the repo its work is done in")
	}
	seen := map[string]bool{}
	for _, p := range j.Projects {
		if !jiraKeyPattern.MatchString(p.Key) {
			return nil, fmt.Errorf("jira's project key %q is not a Jira project key such as ABC", p.Key)
		}
		if seen[p.Key] {
			return nil, fmt.Errorf("jira lists project %s twice", p.Key)
		}
		seen[p.Key] = true
		if !slices.ContainsFunc(repos, func(r Repo) bool { return strings.EqualFold(r.GitHub, p.Repo) }) {
			return nil, fmt.Errorf("jira's project %s names repo %q, which repos does not list", p.Key, p.Repo)
		}
	}
	var err error
	if j.TrustedAccountIDs, err = stringList(f.TrustedAccountIDs, "jira's trusted_account_ids"); err != nil {
		return nil, err
	}
	return j, nil
}

// fileJiraProject is JiraProject as decoded from the file, keeping statuses raw so a wrong one names its project.
type fileJiraProject struct {
	Key             string    `yaml:"key"`
	Repo            string    `yaml:"repo"`
	Statuses        yaml.Node `yaml:"statuses"`
	SubtaskStatuses yaml.Node `yaml:"subtask_statuses"`
}

// jiraStatuses is p's statuses, refusing any that is not a mapping of station keys to status names.
func jiraStatuses(p fileJiraProject) (map[string]string, error) {
	if p.Statuses.Kind == 0 {
		return nil, nil
	}
	var statuses map[string]string
	if p.Statuses.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("jira's project %s: statuses is not a mapping of station keys to status names", p.Key)
	}
	if err := p.Statuses.Decode(&statuses); err != nil {
		return nil, fmt.Errorf("jira's project %s: statuses: %w", p.Key, err)
	}
	for _, station := range slices.Sorted(maps.Keys(statuses)) {
		if station == "" || strings.TrimSpace(statuses[station]) == "" {
			return nil, fmt.Errorf("jira's project %s: statuses names no status for station %q", p.Key, station)
		}
	}
	return statuses, nil
}

// jiraSubtaskStatuses is p's subtask_statuses, refusing a key other than done and dropped and an empty status name.
func jiraSubtaskStatuses(p fileJiraProject) (SubtaskStatuses, error) {
	if p.SubtaskStatuses.Kind == 0 {
		return SubtaskStatuses{}, nil
	}
	if p.SubtaskStatuses.Kind != yaml.MappingNode {
		return SubtaskStatuses{}, fmt.Errorf("jira's project %s: subtask_statuses is not a mapping of done and dropped "+
			"to status names", p.Key)
	}
	var named map[string]string
	if err := p.SubtaskStatuses.Decode(&named); err != nil {
		return SubtaskStatuses{}, fmt.Errorf("jira's project %s: subtask_statuses: %w", p.Key, err)
	}
	for _, key := range slices.Sorted(maps.Keys(named)) {
		if key != "done" && key != "dropped" {
			return SubtaskStatuses{}, fmt.Errorf("jira's project %s: subtask_statuses has %q; only done and dropped "+
				"are read", p.Key, key)
		}
		if strings.TrimSpace(named[key]) == "" {
			return SubtaskStatuses{}, fmt.Errorf("jira's project %s: subtask_statuses names no status for %s", p.Key, key)
		}
	}
	return SubtaskStatuses{Done: named["done"], Dropped: named["dropped"]}, nil
}

// checkJiraAccessIsItsOwn refuses an MCP server naming the variable of the Jira access, which only the gateway reads.
func checkJiraAccessIsItsOwn(c Config) error {
	if c.Jira == nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(c.MCPServers)) {
		if slices.Contains(c.MCPServers[name].AccessEnv(), c.Jira.TokenEnv) {
			return fmt.Errorf("mcp server %s names %s, which holds the Jira access that only the gateway reads; "+
				"leave it out", name, c.Jira.TokenEnv)
		}
	}
	return nil
}

// checkJiraAccessIsNotGitHubs refuses a jira token_env that a GitHub token is read from, as main, an identity's token_env
// or one of the variables GitHub's tools read: the token would go to Jira, or the Jira access to GitHub.
func checkJiraAccessIsNotGitHubs(tokenEnv, main string, ids map[string]Identity) error {
	if tokenEnv == main || mcpclient.HoldsGitHubToken(tokenEnv, nil) {
		return fmt.Errorf("jira's token_env %s is the GitHub token's; give the Jira access its own variable", tokenEnv)
	}
	for _, name := range slices.Sorted(maps.Keys(ids)) {
		if ids[name].TokenEnv == tokenEnv {
			return fmt.Errorf("jira's token_env %s is identity %s's; give the Jira access its own variable", tokenEnv, name)
		}
	}
	return nil
}

// CheckJiraSite wants raw to be a Jira site's https address with a host and no path, query or fragment; http is taken
// for a loopback host only.
func CheckJiraSite(raw string) error {
	if raw == "" {
		return errors.New("jira's site is missing; give the site's address, such as https://example.atlassian.net")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname()))):
		return fmt.Errorf("jira's site %q is not an https address", raw)
	case u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return fmt.Errorf("jira's site %q has a path, a query, a fragment or a user, which a site cannot have", raw)
	}
	return nil
}

// namedOrder gives the names under identities and under outside_reviewers in data, each in the order written, as the
// maps they decode into keep none.
func namedOrder(data []byte) (identities, outside []string, err error) {
	var f struct {
		Identities       yaml.Node `yaml:"identities"`
		OutsideReviewers yaml.Node `yaml:"outside_reviewers"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, nil, fmt.Errorf("read the order of identities and outside_reviewers: %w", err)
	}
	return mappingKeys(f.Identities), mappingKeys(f.OutsideReviewers), nil
}

// mappingKeys gives the keys of a mapping node in order, nil for any other node or an empty mapping.
func mappingKeys(node yaml.Node) []string {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	var keys []string
	for i := 0; i+1 < len(node.Content); i += 2 {
		keys = append(keys, node.Content[i].Value)
	}
	return keys
}

// identityName reports whether name is one an HTTP header carries unchanged, as the gateway's client sends it.
func identityName(name string) bool {
	return name != "" && strings.IndexFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
	}) < 0
}

// identities checks that each identity has exactly one token source, giving nil when there are none.
func identities(file map[string]fileIdentity) (map[string]Identity, error) {
	if len(file) == 0 {
		return nil, nil
	}
	out := make(map[string]Identity, len(file))
	for _, name := range slices.Sorted(maps.Keys(file)) {
		if !identityName(name) {
			return nil, fmt.Errorf("identity %q: a name may hold only letters, digits, '-', '_' and '.'", name)
		}
		f := file[name]
		command, err := stringList(f.TokenCommand, "identity "+name+": token_command")
		if err != nil {
			return nil, err
		}
		hasCommand := f.TokenCommand.Kind != 0
		switch {
		case hasCommand && len(command) == 0:
			return nil, fmt.Errorf("identity %s: token_command is an empty list; name the program to run", name)
		case f.TokenEnv != "" && hasCommand:
			return nil, fmt.Errorf("identity %s has both token_env and token_command; give only one", name)
		case f.TokenEnv == "" && !hasCommand:
			return nil, fmt.Errorf("identity %s has neither token_env nor token_command; give one", name)
		// Code outside the gateway reads SCHEMATICX_ variables, so none of them may hold a token.
		case strings.HasPrefix(f.TokenEnv, "SCHEMATICX_"):
			return nil, fmt.Errorf("identity %s: token_env %s starts with SCHEMATICX_, kept for the program's own "+
				"settings; pick another variable", name, f.TokenEnv)
		}
		out[name] = Identity{TokenEnv: f.TokenEnv, TokenCommand: command}
	}
	return out, nil
}

// mcpServers checks each MCP server with CheckMCPServer, giving nil when there are none.
func mcpServers(file map[string]fileMCPServer, ids map[string]Identity) (map[string]MCPServer, error) {
	if len(file) == 0 {
		return nil, nil
	}
	out := make(map[string]MCPServer, len(file))
	for _, name := range slices.Sorted(maps.Keys(file)) {
		f := file[name]
		command, err := stringList(f.Command, "mcp server "+name+": command")
		if err != nil {
			return nil, err
		}
		env, err := stringList(f.Env, "mcp server "+name+": env")
		if err != nil {
			return nil, err
		}
		// A key given with an empty list must differ from a key left out.
		if f.Command.Kind != 0 && command == nil {
			command = []string{}
		}
		if f.Env.Kind != 0 && env == nil {
			env = []string{}
		}
		s := MCPServer{Command: command, Env: env, URL: f.URL, TokenEnv: f.TokenEnv}
		if err := CheckMCPServer(name, s, ids); err != nil {
			return nil, err
		}
		if len(s.Env) == 0 {
			s.Env = nil
		}
		out[name] = s
	}
	return out, nil
}

// CheckMCPServer checks that server name has a valid name and is either a command with env or a url with token_env,
// naming neither a variable every program gets nor an identity's token_env. A nil Command or Env stands for the key
// left out, an empty one for the key given with an empty list.
func CheckMCPServer(name string, s MCPServer, ids map[string]Identity) error {
	if !factory.IsMCPServerName(name) {
		return fmt.Errorf("mcp server %s: a name holds only letters, digits and hyphens", name)
	}
	hasCommand := s.Command != nil
	switch {
	case hasCommand && s.URL != "":
		return fmt.Errorf("mcp server %s has both command and url; give only one", name)
	case !hasCommand && s.URL == "":
		return fmt.Errorf("mcp server %s has neither command nor url; give one", name)
	case hasCommand && len(s.Command) == 0:
		return fmt.Errorf("mcp server %s: command is an empty list; name the program to run", name)
	case s.URL != "" && s.Env != nil:
		return fmt.Errorf("mcp server %s: env goes with command, not url; send a token with token_env", name)
	case hasCommand && s.TokenEnv != "":
		return fmt.Errorf("mcp server %s: token_env goes with url, not command; pass variables with env", name)
	}
	if s.URL != "" {
		if err := checkMCPURL(s.URL, s.TokenEnv != ""); err != nil {
			return fmt.Errorf("mcp server %s: %w", name, err)
		}
	}
	// A server's variables are kept from every agent, so naming one every program needs would break all runs.
	for _, v := range append(slices.Clone(s.Env), s.TokenEnv) {
		if slices.Contains(mcpclient.StartEnv, v) {
			return fmt.Errorf("mcp server %s names %s, which every program gets already (%s); leave it out",
				name, v, strings.Join(mcpclient.StartEnv, ", "))
		}
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			if v != "" && ids[id].TokenEnv == v {
				return fmt.Errorf("mcp server %s names %s, which holds identity %s's GitHub token that only "+
					"the gateway reads; leave it out", name, v, id)
			}
		}
	}
	return nil
}

// checkMCPURL wants https for a token off loopback; its errors leave raw out, as it may hold a password.
func checkMCPURL(raw string, hasToken bool) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return errors.New("url is not an http or https address")
	case u.User != nil:
		return errors.New("url holds a user or password; pass access with token_env")
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return errors.New("url has a # part, which a server's address may not have; leave it out")
	case hasToken && u.Scheme == "http" && !isLoopback(u.Hostname()):
		return errors.New("url sends token_env's token over plain http; use https")
	}
	return nil
}

// Exact case: Go's transport bypasses HTTP_PROXY only for lower-case localhost, so other spellings may cross a proxy.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// outsideReviewers checks that each outside reviewer has a login and a name neither person nor one of identities',
// giving nil when there are none.
func outsideReviewers(file map[string]string, identities map[string]Identity) (map[string]string, error) {
	if _, ok := identities[PersonName]; ok {
		return nil, fmt.Errorf("identities names %s, which stands for the person in requires; pick another name",
			PersonName)
	}
	if len(file) == 0 {
		return nil, nil
	}
	for _, name := range slices.Sorted(maps.Keys(file)) {
		switch _, isIdentity := identities[name]; {
		case name == PersonName:
			return nil, fmt.Errorf("outside_reviewers names %s, which stands for the person in requires; pick another "+
				"name", PersonName)
		case isIdentity:
			return nil, fmt.Errorf("%s is named in both identities and outside_reviewers; give it only one", name)
		case strings.TrimSpace(file[name]) == "":
			return nil, fmt.Errorf("outside reviewer %s has an empty login; give its GitHub login", name)
		}
	}
	return file, nil
}

// stringList decodes the value of key as a list of strings, giving nil when the key is missing.
func stringList(node yaml.Node, key string) ([]string, error) {
	if node.Kind == 0 {
		return nil, nil
	}
	var list []string
	if node.Kind != yaml.SequenceNode || node.Decode(&list) != nil {
		return nil, fmt.Errorf("%s is not a list of strings", key)
	}
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return nil, fmt.Errorf("%s holds %q, which is not a string", key, item.Value)
		}
	}
	return list, nil
}

func sessionIdleDays(node yaml.Node, listen string) (int, error) {
	if node.Kind == 0 {
		if listen == DefaultListen {
			return DefaultSessionIdleDays, nil
		}
		return RemoteSessionIdleDays, nil
	}
	return positiveInt(node, "session_idle_days", 0)
}

// positiveInt decodes the value of key as a whole number of at least 1, giving fallback when the key is missing.
func positiveInt(node yaml.Node, key string, fallback int) (int, error) {
	if node.Kind == 0 {
		return fallback, nil
	}
	var n int
	if node.ShortTag() != "!!int" || node.Decode(&n) != nil {
		return 0, fmt.Errorf("%s %q is not a whole number", key, node.Value)
	}
	if n < 1 {
		return 0, fmt.Errorf("%s is %d; it must be at least 1", key, n)
	}
	return n, nil
}
