package definition

import (
	"fmt"
	"time"

	"github.com/schematicx/schematicx/internal/factory"
	"go.yaml.in/yaml/v3"
)

// fileFactory is a factory.yaml as written.
type fileFactory struct {
	Name              string          `yaml:"name"`
	Letter            string          `yaml:"letter"`
	Color             string          `yaml:"color"`
	Description       string          `yaml:"description"`
	Model             string          `yaml:"model"`
	SubissueDoneLabel string          `yaml:"subissue_done_label"`
	SpawnLimits       fileSpawnLimits `yaml:"spawn_limits"`
}

// fileSpawnLimits is spawn_limits as written; each value is kept as a node to tell a number from none.
type fileSpawnLimits struct {
	Depth   yaml.Node `yaml:"depth"`
	Waiting yaml.Node `yaml:"waiting"`
	Total   yaml.Node `yaml:"total"`
}

func (f fileFactory) factory(key string) factory.Factory {
	return factory.Factory{
		Key:               key,
		Name:              f.Name,
		Letter:            f.Letter,
		Color:             f.Color,
		Description:       f.Description,
		Model:             f.Model,
		SubissueDoneLabel: f.SubissueDoneLabel,
	}
}

// fileStation is a station file's front matter as written, with what only the file tells: which keys it has.
type fileStation struct {
	StartsOn  fileStartsOn  `yaml:"starts_on"`
	Tools     []fileTool    `yaml:"tools"`
	Next      fileNext      `yaml:"next"`
	WaitsFor  string        `yaml:"waits_for"`
	Spawns    []string      `yaml:"spawns"`
	Context   string        `yaml:"context"`
	Model     string        `yaml:"model"`
	Provider  string        `yaml:"provider"`
	PostsAs   string        `yaml:"posts_as"`
	TimeLimit time.Duration `yaml:"time_limit"`
	MaxVisits int           `yaml:"max_visits"`
	Priority  int           `yaml:"priority"`
	Skip      *fileSkip     `yaml:"skip"`
	// ProviderSet is whether the front matter has the provider key, even with no value.
	ProviderSet bool `yaml:"-"`
	// SkipSet is whether the front matter has the skip key, even bare or null, which decodes to no Skip.
	SkipSet bool `yaml:"-"`
}

func (s fileStation) station(name, prompt string) factory.Station {
	station := factory.Station{
		Name:      name,
		StartsOn:  factory.StartsOn(s.StartsOn),
		Next:      factory.Next(s.Next),
		WaitsFor:  s.WaitsFor,
		Spawns:    s.Spawns,
		Context:   s.Context,
		Model:     s.Model,
		Provider:  s.Provider,
		PostsAs:   s.PostsAs,
		TimeLimit: s.TimeLimit,
		MaxVisits: s.MaxVisits,
		Priority:  s.Priority,
		Prompt:    prompt,
	}
	if s.Tools != nil {
		station.Tools = make([]factory.Tool, len(s.Tools))
		for i, tool := range s.Tools {
			station.Tools[i] = factory.Tool(tool)
		}
	}
	if s.Skip != nil {
		station.Skip = &factory.Skip{When: (*factory.Requires)(s.Skip.When), To: s.Skip.To}
	}
	return station
}

type fileStartsOn struct {
	Label    string   `yaml:"label"`
	Schedule string   `yaml:"schedule"`
	Repos    []string `yaml:"repos"`
	Manual   bool     `yaml:"manual"`
}

type fileSkip struct {
	When *fileRequires `yaml:"when"`
	To   string        `yaml:"to"`
}

type fileRequires struct {
	Approved        []string `yaml:"approved"`
	Passed          []string `yaml:"passed"`
	ThreadsAnswered bool     `yaml:"threads_answered"`
	ChecksPassed    bool     `yaml:"checks_passed"`
}

type fileToolSettings struct {
	MaxOpen  int    `yaml:"max_open"`
	Approval string `yaml:"approval"`
	Into     string `yaml:"into"`
}

type fileTool factory.Tool

// UnmarshalYAML reads a tool written as a bare name or as a one-key map from the name to its settings.
func (t *fileTool) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		t.Name = node.Value
		return nil
	case yaml.MappingNode:
		if len(node.Content) != 2 {
			return fmt.Errorf("line %d: a tool with settings is a map with one key", node.Line)
		}
		t.Name = node.Content[0].Value
		var settings fileToolSettings
		err := node.Content[1].Decode(&settings)
		t.Settings = factory.ToolSettings(settings)
		return err
	case yaml.DocumentNode, yaml.SequenceNode, yaml.AliasNode:
		fallthrough
	default:
		return fmt.Errorf("line %d: a tool is a name or a map from its name to settings", node.Line)
	}
}

type fileNext factory.Next
