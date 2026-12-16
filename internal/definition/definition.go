// Package definition reads a factory definition folder in the format of docs/definition.md.
package definition

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Definition is every factory in a definition folder, sorted by key.
type Definition struct {
	Factories []Factory
}

// Factory is one folder under factories/: its factory.yaml, its optional pr-summary.md and its stations.
type Factory struct {
	Key         string    `yaml:"-"`
	Name        string    `yaml:"name"`
	Letter      string    `yaml:"letter"`
	Color       string    `yaml:"color"`
	Description string    `yaml:"description"`
	Model       string    `yaml:"model"`
	PRSummary   string    `yaml:"-"`
	Stations    []Station `yaml:"-"`
}

// Station is one stations/<name>.md file: its front matter and the prompt after it.
type Station struct {
	Name      string        `yaml:"-"`
	StartsOn  StartsOn      `yaml:"starts_on"`
	Tools     []Tool        `yaml:"tools"`
	Next      Next          `yaml:"next"`
	WaitsFor  string        `yaml:"waits_for"`
	Spawns    []string      `yaml:"spawns"`
	Context   string        `yaml:"context"`
	Model     string        `yaml:"model"`
	TimeLimit time.Duration `yaml:"time_limit"`
	MaxVisits int           `yaml:"max_visits"`
	Prompt    string        `yaml:"-"`
}

// StartsOn says what starts a work item at a station.
type StartsOn struct {
	Label    string   `yaml:"label"`
	Schedule string   `yaml:"schedule"`
	Repos    []string `yaml:"repos"`
	Manual   bool     `yaml:"manual"`
}

// Tool is a tool a station's agent may use, with its settings when it has any.
type Tool struct {
	Name     string
	Settings ToolSettings
}

// ToolSettings are the settings a tool may carry; create_issue uses all three.
type ToolSettings struct {
	MaxOpen  int    `yaml:"max_open"`
	Approval string `yaml:"approval"`
	Into     string `yaml:"into"`
}

// UnmarshalYAML reads a tool written as a bare name or as a one-key map from the name to its settings.
func (t *Tool) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		t.Name = node.Value
		return nil
	case yaml.MappingNode:
		if len(node.Content) != 2 {
			return fmt.Errorf("line %d: a tool with settings is a map with one key", node.Line)
		}
		t.Name = node.Content[0].Value
		return node.Content[1].Decode(&t.Settings)
	default:
		return fmt.Errorf("line %d: a tool is a name or a map from its name to settings", node.Line)
	}
}

// Next is where a work item goes when the agent finishes: one station (or "end"), or a station per outcome.
type Next struct {
	Station  string
	Outcomes map[string]string
}

// UnmarshalYAML reads next written as a station name or as a map from outcome to station.
func (n *Next) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		n.Station = node.Value
		return nil
	case yaml.MappingNode:
		return node.Decode(&n.Outcomes)
	default:
		return fmt.Errorf("line %d: next is a station name or a map from outcome to station", node.Line)
	}
}

// Read loads every factory under dir/factories.
func Read(dir string) (Definition, error) {
	factoriesDir := filepath.Join(dir, "factories")
	entries, err := os.ReadDir(factoriesDir)
	if err != nil {
		return Definition{}, fmt.Errorf("read definition %s: %w", dir, err)
	}
	var def Definition
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		factory, err := readFactory(filepath.Join(factoriesDir, entry.Name()))
		if err != nil {
			return Definition{}, err
		}
		def.Factories = append(def.Factories, factory)
	}
	return def, nil
}

func readFactory(dir string) (Factory, error) {
	var factory Factory
	path := filepath.Join(dir, "factory.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return Factory{}, fmt.Errorf("read factory: %w", err)
	}
	if err := yaml.Unmarshal(data, &factory); err != nil {
		return Factory{}, fmt.Errorf("read factory %s: %w", path, err)
	}
	factory.Key = filepath.Base(dir)

	summary, err := os.ReadFile(filepath.Join(dir, "pr-summary.md"))
	switch {
	case err == nil:
		factory.PRSummary = string(summary)
	case !errors.Is(err, os.ErrNotExist):
		return Factory{}, fmt.Errorf("read pr summary: %w", err)
	}

	paths, err := filepath.Glob(filepath.Join(dir, "stations", "*.md"))
	if err != nil {
		return Factory{}, fmt.Errorf("list stations in %s: %w", dir, err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		station, err := readStation(path)
		if err != nil {
			return Factory{}, err
		}
		factory.Stations = append(factory.Stations, station)
	}
	return factory, nil
}

func readStation(path string) (Station, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Station{}, fmt.Errorf("read station: %w", err)
	}
	front, body, err := splitFrontMatter(data)
	if err != nil {
		return Station{}, fmt.Errorf("read station %s: %w", path, err)
	}
	var station Station
	if err := yaml.Unmarshal(front, &station); err != nil {
		return Station{}, fmt.Errorf("read station %s: %w", path, err)
	}
	station.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	station.Prompt = string(body)
	return station, nil
}

func splitFrontMatter(data []byte) (front, body []byte, err error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	rest, ok := bytes.CutPrefix(data, []byte("---\n"))
	if !ok {
		return nil, nil, errors.New("no front matter: the file must start with a --- line")
	}
	if after, ok := bytes.CutPrefix(rest, []byte("---\n")); ok {
		return nil, after, nil
	}
	front, body, ok = bytes.Cut(rest, []byte("\n---\n"))
	if ok {
		return front, body, nil
	}
	if front, ok = bytes.CutSuffix(rest, []byte("\n---")); ok {
		return front, nil, nil
	}
	return nil, nil, errors.New("front matter has no closing --- line")
}
