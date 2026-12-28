// Package config reads and writes the home's config.yaml: the repositories to work on, the definition folder, the
// address to listen on, how long sessions last, how many agents run at once, the hosts fetch_design may download
// design files from (design_hosts) and the GitHub logins, besides the token's own, whose labels start work
// (trusted_logins), the repositories whose pull requests the factory may merge (may_merge), the zone schedules run
// in (schedule_zone), the GitHub identities stations may post as (identities) and the reviewers outside the factory
// whose approvals an exit may require (outside_reviewers).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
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
	// IdentityOrder are the names of Identities in the order config.yaml writes them.
	IdentityOrder []string `yaml:"-"`
	// OutsideReviewerOrder are the names of OutsideReviewers in the order config.yaml writes them.
	OutsideReviewerOrder []string `yaml:"-"`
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
	if err := writeAtomically(path, data); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

func writeAtomically(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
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
	Repos            []Repo                  `yaml:"repos"`
	Definition       string                  `yaml:"definition"`
	Listen           string                  `yaml:"listen"`
	SessionIdleDays  yaml.Node               `yaml:"session_idle_days"`
	MaxWorking       yaml.Node               `yaml:"max_working"`
	DesignHosts      []string                `yaml:"design_hosts"`
	TrustedLogins    yaml.Node               `yaml:"trusted_logins"`
	MayMerge         yaml.Node               `yaml:"may_merge"`
	CodexCommand     string                  `yaml:"codex_command"`
	ScheduleZone     string                  `yaml:"schedule_zone"`
	Identities       map[string]fileIdentity `yaml:"identities"`
	OutsideReviewers map[string]string       `yaml:"outside_reviewers"`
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
	var f fileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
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
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.SessionIdleDays = days
	c.MaxWorking, err = positiveInt(f.MaxWorking, "max_working", DefaultMaxWorking)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.TrustedLogins, err = stringList(f.TrustedLogins, "trusted_logins")
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.MayMerge, err = stringList(f.MayMerge, "may_merge")
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.ScheduleZone = f.ScheduleZone
	if c.ScheduleZone == "" {
		c.ScheduleZone = DefaultScheduleZone
	}
	if _, err := time.LoadLocation(c.ScheduleZone); err != nil {
		return Config{}, fmt.Errorf("read config %s: schedule_zone %q is not an IANA time zone: %w", path, c.ScheduleZone, err)
	}
	c.Identities, err = identities(f.Identities)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.OutsideReviewers, err = outsideReviewers(f.OutsideReviewers, c.Identities)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.IdentityOrder, c.OutsideReviewerOrder, err = namedOrder(data)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	return c, nil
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
