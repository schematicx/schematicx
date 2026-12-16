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
