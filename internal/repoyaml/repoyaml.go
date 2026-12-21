// Package repoyaml reads a repository's .factory/repo.yaml: the command that checks its work (check), whether a pull
// request needs a person's approval (review) and who merges it (merge). Recreates RepoYamlParsing.parseRepoYaml of
// the old engine at 723c29a5.
package repoyaml

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Path is where the settings file sits in a repository.
const Path = ".factory/repo.yaml"

// The values review and merge may take.
const (
	ReviewPersonApproval = "person_approval"
	ReviewNone           = "none"
	MergePerson          = "person"
	MergeFactory         = "factory"
)

// Settings are a repository's factory settings.
type Settings struct {
	// Check is the command that checks the repository's work, nil when the file names none.
	Check []string
	// Review is ReviewPersonApproval or ReviewNone.
	Review string
	// Merge is MergePerson or MergeFactory.
	Merge string
}

// Defaults are the settings of a repository without the file, or with an empty one.
func Defaults() Settings {
	return Settings{Review: ReviewPersonApproval, Merge: MergePerson}
}

// Parse reads data, the content of repo's (owner/repo) settings file, filling the defaults for what it leaves out.
// Each error starts with "<repo> .factory/repo.yaml: ".
func Parse(repo string, data []byte) (Settings, error) {
	settings, err := parse(data)
	if err != nil {
		return Settings{}, fmt.Errorf("%s %s: %w", repo, Path, err)
	}
	return settings, nil
}

func parse(data []byte) (Settings, error) {
	settings := Defaults()
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Settings{}, fmt.Errorf("not valid YAML: %w", err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return settings, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		return settings, nil
	}
	if root.Kind != yaml.MappingNode {
		return Settings{}, errors.New("must be a mapping")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		var err error
		switch key.Value {
		case "check":
			settings.Check, err = check(value)
		case "review":
			settings.Review, err = oneOf(value, "review", ReviewPersonApproval, ReviewNone)
		case "merge":
			settings.Merge, err = oneOf(value, "merge", MergePerson, MergeFactory)
		default:
			err = fmt.Errorf("unknown setting %s (known: check, merge, review)", key.Value)
		}
		if err != nil {
			return Settings{}, err
		}
	}
	return settings, nil
}

func check(node *yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, errors.New("check must be a list of text")
	}
	if len(node.Content) == 0 {
		return nil, errors.New("check must not be empty or blank")
	}
	command := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return nil, errors.New("check must be a list of text")
		}
		if strings.TrimSpace(item.Value) == "" {
			return nil, errors.New("check must not be empty or blank")
		}
		command = append(command, item.Value)
	}
	return command, nil
}

// oneOf is node's value when it is a or b, and an error naming key otherwise.
func oneOf(node *yaml.Node, key, a, b string) (string, error) {
	if node.Kind == yaml.ScalarNode && (node.Value == a || node.Value == b) && node.ShortTag() == "!!str" {
		return node.Value, nil
	}
	return "", fmt.Errorf("%s must be %s or %s, not %s", key, a, b, describe(node))
}

func describe(node *yaml.Node) string {
	switch node.Kind {
	case yaml.SequenceNode:
		return "a list"
	case yaml.MappingNode:
		return "a mapping"
	case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
		fallthrough
	default:
		return node.Value
	}
}
