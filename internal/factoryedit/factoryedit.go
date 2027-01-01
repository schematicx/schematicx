// Package factoryedit reads a definition folder's factories as the definition editor shows them, each station's file
// as it is on disk, each station file whose front matter cannot be read with its problem, and whether a save writes
// the folder or opens a pull request, and checks an edit of a factory.
package factoryedit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/schematicx/schematicx/internal/definition"
)

// ErrNoFactory is answered for a key that names no folder under the definition's factories.
var ErrNoFactory = errors.New("no such factory")

// SaveBy is how a save of the definition reaches it.
type SaveBy string

const (
	// SaveByFolder writes the definition folder's files.
	SaveByFolder SaveBy = "folder"
	// SaveByPullRequest opens a pull request on the GitHub repository the definition folder is a clone of.
	SaveByPullRequest SaveBy = "pull_request"
)

// Editor reads the definition folder dir and checks edits of it.
type Editor struct {
	dir        string
	served     []string
	identities []string
	outside    []string
	jira       map[string][]string
	tempRoot   string
	github     PullRequests
	saving     sync.Mutex

	names      sync.Mutex
	mcpServers []string
}

// New returns an editor of the definition folder dir. served is the GitHub owner/repo of each served repository, which
// a station's starts_on repos must be among, identities the identity names config.yaml gives, which a station's
// posts_as must be among, and outsideReviewers its outside reviewer names, which with identities and person an exit's
// approved must be among, and mcpServers its MCP server names, which a station's <server>/<tool> tools must name,
// and jiraStations the station keys its Jira projects' statuses name by project, each of which a factory must have. A
// check copies the definition into a new folder under tempRoot, or under the system's temporary folder when tempRoot
// is "". gh opens the pull request of a pull-request save; it may be nil when saves only write the folder.
func New(dir string, served, identities, outsideReviewers, mcpServers []string,
	jiraStations map[string][]string, tempRoot string, gh PullRequests,
) *Editor {
	return &Editor{
		dir: dir, served: served, identities: identities, outside: outsideReviewers, mcpServers: mcpServers,
		jira: jiraStations, tempRoot: tempRoot, github: gh,
	}
}

// SetMCPServers makes mcpServers the MCP server names the checks from now on hold a station's <server>/<tool> tools
// against.
func (e *Editor) SetMCPServers(mcpServers []string) {
	e.names.Lock()
	defer e.names.Unlock()
	e.mcpServers = slices.Clone(mcpServers)
}

func (e *Editor) mcpServerNames() []string {
	e.names.Lock()
	defer e.names.Unlock()
	return e.mcpServers
}

// StationFile is one readable station's file: its name, its path relative to the definition folder with / separators,
// its front matter with the file's key order, the prompt after the front matter and the file's text as it is on disk.
type StationFile struct {
	Name        string
	Path        string
	FrontMatter Map
	Prompt      string
	Raw         string
}

// BrokenStation is a station file whose front matter does not close or is not a YAML map: its name, its path relative
// to the definition folder with / separators, the file's text as it is on disk and the problem with its front matter.
type BrokenStation struct {
	Name    string
	Path    string
	Raw     string
	Problem string
}

// Stations is a factory's station files, the readable ones and the broken ones, each in file-name order.
type Stations struct {
	Files  []StationFile
	Broken []BrokenStation
}

// Map is a YAML map in the file's key order. Its values are strings, bools, ints, float64s, nils, []any and Maps.
type Map []Field

// Field is one key of a Map.
type Field struct {
	Key   string
	Value any
}

// MarshalJSON writes the map as a JSON object with its keys in order.
func (m Map) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range m {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := json.Marshal(f.Key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(f.Value)
		if err != nil {
			return nil, fmt.Errorf("key %s: %w", f.Key, err)
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Stations returns the station files of factory key, factories/<key>/stations/*.md, in file-name order, a file whose
// front matter cannot be split or decoded among the broken ones. A key that names no factory folder answers
// ErrNoFactory; a station file that cannot be read answers its error.
func (e *Editor) Stations(key string) (Stations, error) {
	factories, err := os.ReadDir(filepath.Join(e.dir, "factories"))
	if err != nil {
		return Stations{}, fmt.Errorf("read factories of %s: %w", e.dir, err)
	}
	if !slices.ContainsFunc(factories, func(f os.DirEntry) bool { return f.IsDir() && f.Name() == key }) {
		return Stations{}, fmt.Errorf("factory %s: %w", key, ErrNoFactory)
	}
	rel := "factories/" + key + "/stations"
	entries, err := os.ReadDir(filepath.Join(e.dir, filepath.FromSlash(rel)))
	if err != nil {
		return Stations{}, fmt.Errorf("read stations of factory %s: %w", key, err)
	}
	stations := Stations{Files: []StationFile{}, Broken: []BrokenStation{}}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if entry.IsDir() || !ok {
			continue
		}
		path := rel + "/" + entry.Name()
		raw, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(path)))
		if err != nil {
			return Stations{}, fmt.Errorf("read station %s: %w", path, err)
		}
		station, problem := parseStation(path, name, raw)
		if problem != nil {
			stations.Broken = append(stations.Broken, BrokenStation{
				Name: name, Path: path, Raw: string(raw), Problem: problem.Error(),
			})
			continue
		}
		stations.Files = append(stations.Files, station)
	}
	return stations, nil
}

func parseStation(path, name string, raw []byte) (StationFile, error) {
	front, prompt, err := definition.SplitFrontMatter(raw)
	if err != nil {
		return StationFile{}, err
	}
	frontMatter, err := decodeFrontMatter(front)
	if err != nil {
		return StationFile{}, fmt.Errorf("front matter: %w", err)
	}
	return StationFile{Name: name, Path: path, FrontMatter: frontMatter, Prompt: string(prompt), Raw: string(raw)}, nil
}

func decodeFrontMatter(front []byte) (Map, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(front)).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Map{}, nil
		}
		return nil, err
	}
	// As the definition loader: a document without a node is an empty map, an explicit null is not a map.
	if len(doc.Content) == 0 {
		return Map{}, nil
	}
	value, err := toValue(&doc)
	if err != nil {
		return nil, err
	}
	v, ok := value.(Map)
	if !ok {
		return nil, errors.New("not a YAML map")
	}
	return v, nil
}

// toValue walks the node rather than decoding it into a Go map, which would lose the key order.
func toValue(node *yaml.Node) (any, error) {
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil, nil
		}
		return toValue(node.Content[0])
	case yaml.MappingNode:
		m := make(Map, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			value, err := toValue(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			m = append(m, Field{Key: node.Content[i].Value, Value: value})
		}
		return m, nil
	case yaml.SequenceNode:
		list := make([]any, 0, len(node.Content))
		for _, item := range node.Content {
			value, err := toValue(item)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		return list, nil
	case yaml.ScalarNode:
		if node.ShortTag() == "!!timestamp" {
			return node.Value, nil
		}
		var value any
		if err := node.Decode(&value); err != nil {
			return nil, fmt.Errorf("line %d: %w", node.Line, err)
		}
		return value, nil
	case yaml.AliasNode:
		fallthrough
	default:
		return nil, fmt.Errorf("line %d: unexpected YAML node", node.Line)
	}
}

// SaveBy answers SaveByPullRequest when the definition folder is inside a git work tree whose origin is a GitHub
// repository, else SaveByFolder.
func (e *Editor) SaveBy(ctx context.Context) SaveBy {
	top, err := gitOut(ctx, e.dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return SaveByFolder
	}
	if _, err := originRepo(ctx, top); err != nil {
		return SaveByFolder
	}
	return SaveByPullRequest
}
