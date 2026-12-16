// Package config reads and writes the home's config.yaml: the repositories to work on, the definition folder, the
// address to listen on and how long sessions last.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v3"
)

// Defaults for the fields a config file may leave out.
const (
	DefaultListen          = "127.0.0.1:4600"
	DefaultSessionIdleDays = 90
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

// Write writes c to path as YAML, readable only by the owner.
func Write(path string, c Config) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode config %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// Load reads the config at path, rejecting unknown keys, and fills DefaultListen and DefaultSessionIdleDays where
// the file leaves them out.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var c Config
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.SessionIdleDays == 0 {
		c.SessionIdleDays = DefaultSessionIdleDays
	}
	return c, nil
}
