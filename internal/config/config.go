// Package config reads and writes the home's config.yaml: the repositories to work on, the definition folder, the
// address to listen on and how long sessions last.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Defaults for the fields a config file may leave out.
const (
	DefaultListen          = "127.0.0.1:4600"
	DefaultSessionIdleDays = 90
	// RemoteSessionIdleDays is the session default for any other listen address, which more than this machine may reach.
	RemoteSessionIdleDays = 7
)

// Config is the content of config.yaml.
type Config struct {
	Repos           []Repo `yaml:"repos"`
	Definition      string `yaml:"definition"`
	Listen          string `yaml:"listen"`
	SessionIdleDays int    `yaml:"session_idle_days"`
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

// fileConfig is Config as decoded from the file, keeping session_idle_days raw so a missing key differs from 0.
type fileConfig struct {
	Repos           []Repo    `yaml:"repos"`
	Definition      string    `yaml:"definition"`
	Listen          string    `yaml:"listen"`
	SessionIdleDays yaml.Node `yaml:"session_idle_days"`
}

// Load reads the config at path, rejecting unknown keys. It fills DefaultListen where listen is left out, and where
// session_idle_days is left out fills DefaultSessionIdleDays for DefaultListen and RemoteSessionIdleDays otherwise. A
// session_idle_days that is not a whole number of at least 1 is an error.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var f fileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c := Config{Repos: f.Repos, Definition: f.Definition, Listen: f.Listen}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	days, err := sessionIdleDays(f.SessionIdleDays, c.Listen)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	c.SessionIdleDays = days
	return c, nil
}

func sessionIdleDays(node yaml.Node, listen string) (int, error) {
	if node.Kind == 0 {
		if listen == DefaultListen {
			return DefaultSessionIdleDays, nil
		}
		return RemoteSessionIdleDays, nil
	}
	var days int
	if node.ShortTag() != "!!int" || node.Decode(&days) != nil {
		return 0, fmt.Errorf("session_idle_days %q is not a whole number of days", node.Value)
	}
	if days < 1 {
		return 0, fmt.Errorf("session_idle_days is %d; it must be at least 1", days)
	}
	return days, nil
}
