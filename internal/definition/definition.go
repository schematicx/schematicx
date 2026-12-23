// Package definition reads a factory definition folder in the format of docs/definition.md.
package definition

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/schematicx/schematicx/internal/schedule"
)

// Definition is every factory in a definition folder, sorted by key.
type Definition struct {
	Factories []Factory
}

// Factory is one folder under factories/: its factory.yaml, its optional pr-summary.md and its stations.
type Factory struct {
	Key         string `yaml:"-"`
	Name        string `yaml:"name"`
	Letter      string `yaml:"letter"`
	Color       string `yaml:"color"`
	Description string `yaml:"description"`
	Model       string `yaml:"model"`
	// SubissueDoneLabel marks a sub-issue whose work is merged; DefaultSubissueDoneLabel when factory.yaml leaves it out.
	SubissueDoneLabel string    `yaml:"subissue_done_label"`
	PRSummary         string    `yaml:"-"`
	Stations          []Station `yaml:"-"`
}

// Station is one stations/<name>.md file: its front matter and the prompt after it.
type Station struct {
	Name     string   `yaml:"-"`
	StartsOn StartsOn `yaml:"starts_on"`
	Tools    []Tool   `yaml:"tools"`
	Next     Next     `yaml:"next"`
	WaitsFor string   `yaml:"waits_for"`
	Spawns   []string `yaml:"spawns"`
	Context  string   `yaml:"context"`
	Model    string   `yaml:"model"`
	Provider string   `yaml:"provider"`
	// PostsAs names the config.yaml identity whose token posts the station's PR comments; empty for the main token.
	PostsAs string `yaml:"posts_as"`
	// ProviderSet is whether the station's front matter has the provider key, even with no value.
	ProviderSet bool          `yaml:"-"`
	TimeLimit   time.Duration `yaml:"time_limit"`
	MaxVisits   int           `yaml:"max_visits"`
	Prompt      string        `yaml:"-"`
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
	case yaml.DocumentNode, yaml.SequenceNode, yaml.AliasNode:
		fallthrough
	default:
		return fmt.Errorf("line %d: a tool is a name or a map from its name to settings", node.Line)
	}
}

// Next is where a work item goes when the agent finishes: one exit, or an exit per outcome. An exit is a station name
// (or "end"), or a map {to, requires} that also sets what must hold before a work item leaves through it.
type Next struct {
	Station  string
	Outcomes map[string]string
	// Requires holds the conditions of each exit that has a requires key, by its outcome, "" for the single exit. An
	// exit without the key is absent; one written requires: {} holds an empty Requires.
	Requires map[string]*Requires
}

// Requires is what must hold before a work item may leave through an exit.
type Requires struct {
	// Approved names the identities and outside reviewers whose latest review must approve; person is the person.
	Approved        []string `yaml:"approved"`
	Passed          []string `yaml:"passed"`
	ThreadsAnswered bool     `yaml:"threads_answered"`
	ChecksPassed    bool     `yaml:"checks_passed"`
}

// PersonApprover is the name in approved that stands for the person rather than a config.yaml identity or outside
// reviewer.
const PersonApprover = "person"

// ExitRequires returns the conditions on the exit of outcome, "" for the single exit, and nil when it has no requires.
func (n Next) ExitRequires(outcome string) *Requires {
	return n.Requires[outcome]
}

type exit struct {
	To       string    `yaml:"to"`
	Requires *Requires `yaml:"requires"`
}

func (e *exit) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		e.To = node.Value
		return nil
	case yaml.MappingNode:
		type plain exit
		return node.Decode((*plain)(e))
	case yaml.DocumentNode, yaml.SequenceNode, yaml.AliasNode:
		fallthrough
	default:
		return fmt.Errorf("line %d: an exit is a station name or a map with to and requires", node.Line)
	}
}

// isExitMap reports whether a next map is one exit written {to, requires} rather than a map from outcome to exit.
func isExitMap(node *yaml.Node) bool {
	return mapValue(node, "to") != nil || mapValue(node, "requires") != nil
}

// UnmarshalYAML reads next written as one exit or as a map from outcome to exit.
func (n *Next) UnmarshalYAML(node *yaml.Node) error {
	node = resolve(node)
	switch {
	case node.Kind == yaml.ScalarNode:
		n.Station = node.Value
		return nil
	case node.Kind == yaml.MappingNode && isExitMap(node):
		var e exit
		if err := node.Decode(&e); err != nil {
			return err
		}
		n.Station = e.To
		if e.Requires != nil {
			n.Requires = map[string]*Requires{"": e.Requires}
		}
		return nil
	case node.Kind == yaml.MappingNode:
		var exits map[string]exit
		if err := node.Decode(&exits); err != nil {
			return err
		}
		n.Outcomes = make(map[string]string, len(exits))
		for outcome, e := range exits {
			n.Outcomes[outcome] = e.To
			if e.Requires != nil {
				if n.Requires == nil {
					n.Requires = map[string]*Requires{}
				}
				n.Requires[outcome] = e.Requires
			}
		}
		return nil
	default:
		return fmt.Errorf("line %d: next is one exit or a map from outcome to exit", node.Line)
	}
}

// Problem is one fault in a definition: the file it is in, relative to the definition folder, and the key at fault.
type Problem struct {
	File    string
	Key     string
	Message string
}

func (p Problem) String() string {
	if p.Key == "" {
		return p.File + ": " + p.Message
	}
	return p.File + ": " + p.Key + ": " + p.Message
}

// ProblemErrors is every fault found in a definition, in file order. Read returns it as its error.
type ProblemErrors []Problem

func (ps ProblemErrors) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.String()
	}
	return strings.Join(lines, "\n")
}

// keys is the keys a map may hold; a key's value is the keys allowed below it, or nil when it is not a checked map.
type keys map[string]keys

var (
	factoryKeys = keys{
		"name": nil, "letter": nil, "color": nil, "description": nil, "model": nil,
		"subissue_done_label": nil,
	}
	stationKeys = keys{
		"starts_on":  {"label": nil, "schedule": nil, "repos": nil, "manual": nil},
		"tools":      nil,
		"next":       nil,
		"waits_for":  nil,
		"spawns":     nil,
		"context":    nil,
		"model":      nil,
		"provider":   nil,
		"time_limit": nil,
		"max_visits": nil,
		"posts_as":   nil,
	}
	toolSettingKeys = keys{"max_open": nil, "approval": nil, "into": nil}
	exitKeys        = keys{
		"to":       nil,
		"requires": {"approved": nil, "passed": nil, "threads_answered": nil, "checks_passed": nil},
	}

	requiredFactoryKeys = []string{"name", "letter", "color"}
	requiredStationKeys = []string{"next"}
)

// DefaultSubissueDoneLabel is the label of a merged sub-issue for a factory that sets no subissue_done_label.
const DefaultSubissueDoneLabel = "factory:subissue-done"

// SubissueDone is the label that marks a sub-issue of this factory's work items as merged.
func (f Factory) SubissueDone() string {
	if label := strings.TrimSpace(f.SubissueDoneLabel); label != "" {
		return label
	}
	return DefaultSubissueDoneLabel
}

var kebabCase = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Read loads every factory under dir/factories. A fault in the definition files comes back as a ProblemErrors error
// holding every fault across all files; any other error means the folder itself could not be read.
func Read(dir string) (Definition, error) {
	factoriesDir := filepath.Join(dir, "factories")
	entries, err := os.ReadDir(factoriesDir)
	if err != nil {
		return Definition{}, fmt.Errorf("read definition %s: %w", dir, err)
	}
	r := reader{dir: dir}
	var def Definition
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		def.Factories = append(def.Factories, r.readFactory(entry.Name()))
	}
	r.checkConsistency(def)
	if len(r.problems) > 0 {
		return def, r.problems
	}
	return def, nil
}

type reader struct {
	dir      string
	problems ProblemErrors
}

func (r *reader) add(file, key, message string) {
	r.problems = append(r.problems, Problem{File: file, Key: key, Message: message})
}

func (r *reader) readFactory(key string) Factory {
	factory := Factory{Key: key}
	rel := "factories/" + key
	if !kebabCase.MatchString(key) {
		r.add(rel, key, "factory folder name is not lowercase kebab-case")
	}
	dir := filepath.Join(r.dir, filepath.FromSlash(rel))

	file := rel + "/factory.yaml"
	data, err := os.ReadFile(filepath.Join(dir, "factory.yaml")) //nolint:gosec // the path is under the definition folder Read was given: the operator's, or an edit's temp copy
	if err != nil {
		r.add(file, "", fmt.Sprintf("read factory: %v", err))
	} else {
		r.decode(file, data, factoryKeys, requiredFactoryKeys, &factory)
	}
	factory.SubissueDoneLabel = factory.SubissueDone()

	summary, err := os.ReadFile(filepath.Join(dir, "pr-summary.md")) //nolint:gosec // the path is under the definition folder Read was given: the operator's, or an edit's temp copy
	switch {
	case err == nil:
		factory.PRSummary = string(summary)
	case !errors.Is(err, os.ErrNotExist):
		r.add(rel+"/pr-summary.md", "", fmt.Sprintf("read pr summary: %v", err))
	}

	entries, err := os.ReadDir(filepath.Join(dir, "stations"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.add(rel+"/stations", "", fmt.Sprintf("list stations: %v", err))
		return factory
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, "stations", entry.Name())
		factory.Stations = append(factory.Stations, r.readStation(rel+"/stations/"+entry.Name(), path))
	}
	return factory
}

func (r *reader) readStation(file, path string) Station {
	station := Station{Name: strings.TrimSuffix(filepath.Base(path), ".md")}
	if !kebabCase.MatchString(station.Name) {
		r.add(file, station.Name, "station file name is not lowercase kebab-case")
	}
	data, err := os.ReadFile(path) //nolint:gosec // the path is a station file listed in the definition folder Read was given
	if err != nil {
		r.add(file, "", fmt.Sprintf("read station: %v", err))
		return station
	}
	front, body, err := SplitFrontMatter(data)
	if err != nil {
		r.add(file, "", err.Error())
		return station
	}
	station.Prompt = string(body)
	if root := r.decode(file, front, stationKeys, requiredStationKeys, &station); root != nil {
		station.ProviderSet = mapValue(root, "provider") != nil
		r.checkNext(file, mapValue(root, "next"))
	}
	return station
}

// checkNext refuses an exit that names no station, and one written as a map that has an unknown key.
func (r *reader) checkNext(file string, next *yaml.Node) {
	if next == nil || next.Kind != yaml.MappingNode {
		return
	}
	if isExitMap(next) {
		r.checkExit(file, "next", next)
		return
	}
	r.checkOutcomes(file, next, map[string]bool{}, map[*yaml.Node]bool{})
}

// checkOutcomes checks each outcome's exit of outcomes, also those a YAML merge key brings in, which decoding keeps.
// An outcome in set is skipped: a map that merges this one sets it, and YAML lets that key win. visited holds the maps
// already checked, so a map that merges itself through an alias is not followed forever.
func (r *reader) checkOutcomes(file string, outcomes *yaml.Node, set map[string]bool, visited map[*yaml.Node]bool) {
	if visited[outcomes] {
		return
	}
	visited[outcomes] = true
	own := maps.Clone(set)
	for i := 0; i+1 < len(outcomes.Content); i += 2 {
		if !isMergeKey(outcomes.Content[i]) {
			own[resolve(outcomes.Content[i]).Value] = true
		}
	}
	for i := 0; i+1 < len(outcomes.Content); i += 2 {
		keyNode, value := resolve(outcomes.Content[i]), resolve(outcomes.Content[i+1])
		key := "next." + keyNode.Value
		switch {
		case isMergeKey(outcomes.Content[i]):
			merged := []*yaml.Node{value}
			if value.Kind == yaml.SequenceNode {
				merged = value.Content
			}
			for _, m := range merged {
				if m = resolve(m); m.Kind == yaml.MappingNode {
					r.checkOutcomes(file, m, own, visited)
				}
			}
		case set[keyNode.Value]:
		case keyNode.ShortTag() != "!!str":
			r.add(file, key, fmt.Sprintf("an outcome is a plain string, not %s", keyNode.ShortTag()))
		case value.Kind == yaml.MappingNode:
			r.checkExit(file, key, value)
		case isEmpty(value):
			r.add(file, key, "an outcome needs the station it leads to")
		}
	}
}

func (r *reader) checkExit(file, key string, node *yaml.Node) {
	r.checkKeys(file, node, exitKeys, key+".")
	if to := mapValue(node, "to"); to == nil || isEmpty(to) {
		r.add(file, key+".to", "an exit written as a map needs to: the station it leads to")
	}
}

// decode checks the keys of a YAML map before decoding it, so a fault names its key rather than only a line.
// Decoding into a yaml.Node keeps duplicate keys, and decoding one pair at a time would let the last one win silently.
func (r *reader) checkDuplicates(file string, root *yaml.Node) {
	seen := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key := resolve(root.Content[i]).Value
		if seen[key] {
			r.add(file, key, fmt.Sprintf("line %d: key appears more than once", root.Content[i].Line))
		}
		seen[key] = true
	}
}

// It returns the decoded map, nil when the data is not one YAML map.
func (r *reader) decode(file string, data []byte, allowed keys, required []string, out any) *yaml.Node {
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		r.add(file, "", err.Error())
		return nil
	}
	// yaml.Unmarshal would read only the first document and ignore a broken second one.
	var next yaml.Node
	if err := decoder.Decode(&next); !errors.Is(err, io.EOF) {
		r.add(file, "", "holds more than one YAML document")
		return nil
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		r.add(file, "", fmt.Sprintf("line %d: must be a map of keys", root.Line))
		return nil
	}
	for _, key := range required {
		switch value := mapValue(root, key); {
		case value == nil:
			r.add(file, key, "required key is missing")
		case isEmpty(value):
			r.add(file, key, "required key has no value")
		}
	}
	if letter := mapValue(root, "letter"); letter != nil && letter.Kind == yaml.ScalarNode {
		if n := utf8.RuneCountInString(letter.Value); n > 2 {
			r.add(file, "letter", fmt.Sprintf("letter %s is %d characters, at most 2", letter.Value, n))
		}
	}
	r.checkDuplicates(file, root)
	r.checkKeys(file, root, allowed, "")
	if tools := mapValue(root, "tools"); tools != nil && tools.Kind == yaml.SequenceNode {
		for _, tool := range tools.Content {
			tool = resolve(tool)
			if tool.Kind != yaml.MappingNode || len(tool.Content) != 2 {
				continue
			}
			if settings := resolve(tool.Content[1]); settings.Kind == yaml.MappingNode {
				r.checkKeys(file, settings, toolSettingKeys, "tools."+tool.Content[0].Value+".")
			}
		}
	}
	// One key at a time, so a bad value is reported under its key and its siblings are still read and checked.
	for i := 0; i+1 < len(root.Content); i += 2 {
		pair := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: root.Content[i : i+2]}
		if err := pair.Decode(out); err != nil {
			r.add(file, resolve(root.Content[i]).Value, err.Error())
		}
	}
	return root
}

func (r *reader) checkKeys(file string, node *yaml.Node, allowed keys, prefix string) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode, value := resolve(node.Content[i]), resolve(node.Content[i+1])
		key := keyNode.Value
		// A tag such as !!binary makes decoding read another name than the one checked here.
		if keyNode.ShortTag() != "!!str" && !isMergeKey(node.Content[i]) {
			r.add(file, prefix+key, fmt.Sprintf("a key is a plain string, not %s", keyNode.ShortTag()))
			continue
		}
		below, ok := allowed[key]
		if !ok {
			r.add(file, prefix+key, "unknown key")
			continue
		}
		if below != nil && value.Kind == yaml.MappingNode {
			r.checkKeys(file, value, below, prefix+key+".")
		}
	}
}

// checkConsistency runs the rules that span files, as the Kotlin engine's ValidateDefinition did.
func (r *reader) checkConsistency(def Definition) {
	letters := map[string]string{}
	for _, factory := range def.Factories {
		rel := "factories/" + factory.Key
		if factory.Letter != "" {
			// References show the letter in upper case (workitem.Ref), so g and G would both make G-1.
			letter := strings.ToUpper(factory.Letter)
			if other, ok := letters[letter]; ok {
				r.add(rel+"/factory.yaml", "letter", fmt.Sprintf("letter %s is also used by factory %s", factory.Letter, other))
			} else {
				letters[letter] = factory.Key
			}
		}
		r.checkFactory(rel, factory)
	}
}

func (r *reader) checkFactory(rel string, factory Factory) {
	names := map[string]bool{"end": true}
	for _, station := range factory.Stations {
		names[station.Name] = true
	}
	labels := map[string]string{}
	started := false
	for _, station := range factory.Stations {
		file := rel + "/stations/" + station.Name + ".md"
		if station.Next.Station != "" && !names[station.Next.Station] {
			r.add(file, "next", fmt.Sprintf("no station %s in factory %s", station.Next.Station, factory.Key))
		}
		outcomes := make([]string, 0, len(station.Next.Outcomes))
		for outcome := range station.Next.Outcomes {
			outcomes = append(outcomes, outcome)
		}
		sort.Strings(outcomes)
		for _, outcome := range outcomes {
			// checkNext refuses an exit that names no station.
			if target := station.Next.Outcomes[outcome]; target != "" && !names[target] {
				r.add(file, "next."+outcome, fmt.Sprintf("no station %s in factory %s", target, factory.Key))
			}
		}
		r.checkWorktree(file, station.Tools)
		r.checkWaits(file, station)
		r.checkSpawns(file, station, factory)
		r.checkProvider(file, station)
		r.checkPostsAs(file, station)
		r.checkPassed(file, station.Next, factory)
		on := station.StartsOn
		on.Label, on.Schedule = strings.TrimSpace(on.Label), strings.TrimSpace(on.Schedule)
		if on.Label != "" || on.Schedule != "" || on.Manual {
			started = true
		}
		if on.Label != "" {
			if other, ok := labels[on.Label]; ok {
				r.add(file, "starts_on.label", fmt.Sprintf("label %s also starts station %s", on.Label, other))
			} else {
				labels[on.Label] = station.Name
			}
		}
		if on.Schedule != "" {
			if message := scheduleProblem(on.Schedule); message != "" {
				r.add(file, "starts_on.schedule", message)
			}
		} else if len(on.Repos) > 0 && !station.IsWaitStation() {
			r.add(file, "starts_on.repos", "starts_on repos needs a schedule: repos names where a scheduled start runs")
		}
	}
	if !started {
		r.add(rel+"/factory.yaml", "starts_on", "no station has starts_on, so nothing can start the factory")
	}
	r.checkMergeRequires(rel, factory)
}

// checkMergeRequires refuses a merge station without one exit for merge_pr to judge, and that exit when it leaves out
// requires, so the conditions of a merge are written in the definition rather than built into merge_pr; requires: {}
// states that there are none.
func (r *reader) checkMergeRequires(rel string, factory Factory) {
	// A station that merges reviews nothing on the main line, so passed could never name it.
	reviews := func(s Station) bool { return s.IsReviewStation() && !s.Merges() }
	review := ""
	if slices.ContainsFunc(factory.Stations, func(s Station) bool { return s.Name == "review" && reviews(s) }) {
		review = "review"
	} else if i := slices.IndexFunc(factory.Stations, reviews); i >= 0 {
		review = factory.Stations[i].Name
	}
	for _, station := range factory.Stations {
		if !station.Merges() {
			continue
		}
		file := rel + "/stations/" + station.Name + ".md"
		outcome, err := station.MergeExit()
		if err != nil {
			r.add(file, "next", err.Error())
			continue
		}
		if station.Next.ExitRequires(outcome) != nil {
			continue
		}
		key, exit, indent := "next", "", "  "
		if outcome != "" {
			key, exit, indent = "next."+outcome, "  "+outcome+":\n", "    "
		}
		to := station.Next.Station
		if outcome != "" {
			to = station.Next.Outcomes[outcome]
		}
		which := "the exit to end of a merge station"
		if to != "end" {
			which = "the exit to " + to + " of a merge station without an exit to end"
		}
		passed, note := indent+"  passed: ["+review+"]\n", ""
		if review == "" {
			passed, note = "", " The factory has no review station, so passed is left out: add one and name it in "+
				"passed: [<station>]."
		}
		r.add(file, key, which+" needs requires, the conditions that must hold before it merges (requires: {} for "+
			"none)."+note+" The conditions closest to the built-in rules, ready to paste:\nnext:\n"+exit+indent+"to: "+
			to+"\n"+indent+"requires:\n"+passed+indent+"  threads_answered: true\n"+indent+"  checks_passed: true")
	}
}

// MergeExit is the outcome of the exit whose conditions merge_pr judges, "" for a single exit: the exit to end, else
// the station's only exit. merge_pr judges them before the agent names an outcome, so there is exactly one such exit;
// the error says why there is none.
func (s Station) MergeExit() (string, error) {
	if s.Next.Station != "" {
		return "", nil
	}
	keys := slices.Sorted(maps.Keys(s.Next.Outcomes))
	var toEnd []string
	for _, key := range keys {
		if s.Next.Outcomes[key] == "end" {
			toEnd = append(toEnd, key)
		}
	}
	switch {
	case len(toEnd) == 1:
		return toEnd[0], nil
	case len(toEnd) > 1:
		return "", fmt.Errorf("a merge station has one exit to end, as merge_pr checks its conditions before the "+
			"outcome is named; %s all lead to end", strings.Join(toEnd, ", "))
	case len(keys) == 1:
		return keys[0], nil
	}
	return "", errors.New("a merge station needs an exit to end, or a single exit, whose conditions merge_pr checks")
}

const (
	minScheduleGap  = 5 * time.Minute
	scheduleGapRuns = 500
)

var scheduleGapStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// scheduleProblem says what is wrong with a schedule, or "" when it is fine. Recreates Schedule.parse of the Kotlin
// engine: the gap is checked over a fixed window in UTC, so the verdict does not depend on the day check runs.
func scheduleProblem(text string) string {
	cron, err := schedule.Parse(text)
	switch {
	case errors.Is(err, schedule.ErrShape):
		return fmt.Sprintf(`starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "%s"`, text)
	case err != nil:
		return fmt.Sprintf(`starts_on schedule is not a valid cron string "%s": %v`, text, err)
	}
	runs := cron.NextRuns(scheduleGapStart, time.UTC, scheduleGapRuns)
	if len(runs) == 0 {
		return fmt.Sprintf(`starts_on schedule "%s" never runs`, text)
	}
	var smallest time.Duration
	for i := 1; i < len(runs); i++ {
		if gap := runs[i].Sub(runs[i-1]); smallest == 0 || gap < smallest {
			smallest = gap
		}
	}
	if smallest > 0 && smallest < minScheduleGap {
		return fmt.Sprintf(`starts_on schedule "%s" can run twice within %d minutes; the minimum gap between runs is %d minutes`,
			text, int(smallest.Minutes()), int(minScheduleGap.Minutes()))
	}
	return ""
}

// CheckRepos refuses a starts_on repo that the server does not serve; served is the GitHub owner/repo of each served
// repository, matched case-insensitively.
func CheckRepos(def Definition, served []string) ProblemErrors {
	var problems ProblemErrors
	for _, factory := range def.Factories {
		for _, station := range factory.Stations {
			for _, repo := range station.StartsOn.Repos {
				if !slices.ContainsFunc(served, func(s string) bool { return strings.EqualFold(s, strings.TrimSpace(repo)) }) {
					problems = append(problems, Problem{
						File:    "factories/" + factory.Key + "/stations/" + station.Name + ".md",
						Key:     "starts_on.repos",
						Message: fmt.Sprintf("repo %s is not served: add it to repos in config.yaml", repo),
					})
				}
			}
		}
	}
	return problems
}

// CheckIdentities refuses a posts_as naming an identity that is not among identities, the names config.yaml gives, and
// an approved name of an exit's requires that is neither person nor among identities or outsideReviewers.
func CheckIdentities(def Definition, identities, outsideReviewers []string) ProblemErrors {
	var problems ProblemErrors
	for _, factory := range def.Factories {
		for _, station := range factory.Stations {
			file := "factories/" + factory.Key + "/stations/" + station.Name + ".md"
			if station.PostsAs != "" && !slices.Contains(identities, station.PostsAs) {
				problems = append(problems, Problem{
					File: file,
					Key:  "posts_as",
					Message: fmt.Sprintf("station %s of factory %s posts as identity %s, which config.yaml does not "+
						"name: add it to identities in config.yaml", station.Name, factory.Key, station.PostsAs),
				})
			}
			problems = append(problems, checkApprovers(file, station.Next, identities, outsideReviewers)...)
		}
	}
	return problems
}

func checkApprovers(file string, next Next, identities, outsideReviewers []string) ProblemErrors {
	var problems ProblemErrors
	for _, outcome := range slices.Sorted(maps.Keys(next.Requires)) {
		key := "next.requires.approved"
		if outcome != "" {
			key = "next." + outcome + ".requires.approved"
		}
		for _, name := range next.Requires[outcome].Approved {
			if name == PersonApprover || slices.Contains(identities, name) || slices.Contains(outsideReviewers, name) {
				continue
			}
			problems = append(problems, Problem{
				File: file, Key: key,
				Message: fmt.Sprintf("approved names %s, which is neither person nor an identity or outside reviewer "+
					"config.yaml names: add it to identities or outside_reviewers in config.yaml", name),
			})
		}
	}
	return problems
}

var (
	implementedWaits = []string{"pr_merged", "person_approval", "person_reply"}
	deferredWaits    = []string{"spec_pr_merged", "spec_pr_approved"}
)

// checkWaits refuses a waits_for value the engine cannot wait for, and a wait station that carries agent settings.
// Recreates the WAITS_FOR rules of the Kotlin engine's FactoryDefinition.
func (r *reader) checkWaits(file string, station Station) {
	switch {
	case station.WaitsFor == "", slices.Contains(implementedWaits, station.WaitsFor):
	case slices.Contains(deferredWaits, station.WaitsFor):
		r.add(file, "waits_for", station.WaitsFor+" is not implemented yet")
	default:
		r.add(file, "waits_for", fmt.Sprintf("unknown value %s: use %s", station.WaitsFor,
			strings.Join(implementedWaits, ", ")))
	}
	if !station.IsWaitStation() {
		return
	}
	if len(station.Next.Outcomes) > 0 {
		r.add(file, "next", "a wait station has no agent to name an outcome: next is one station or end")
	}
	if len(station.Tools) > 0 {
		r.add(file, "tools", "a wait station has no agent to use tools")
	}
	if station.StartsOn.isSet() {
		r.add(file, "starts_on", "a wait station has no agent to start: a work item only waits there")
	}
	if station.Model != "" {
		r.add(file, "model", "a wait station has no agent to run a model")
	}
	if requires := station.Next.ExitRequires(""); station.WaitsFor == "person_reply" && requires != nil &&
		requires.ThreadsAnswered {
		r.add(file, "next.requires.threads_answered", "a wait for a person's reply ends on a thread that waits for an "+
			"answer, so threads_answered could never hold when it ends")
	}
}

// checkSpawns refuses spawns no helper agent could run at, and spawn or wait listed as tools, as spawns gives them.
// Recreates GraphValidation.spawnProblem of the Kotlin engine.
func (r *reader) checkSpawns(file string, station Station, factory Factory) {
	for _, tool := range station.Tools {
		if tool.Name == "spawn" || tool.Name == "wait" {
			r.add(file, "tools", tool.Name+" comes with spawns: list the stations under spawns instead")
		}
	}
	if len(station.Spawns) == 0 {
		return
	}
	if station.IsWaitStation() {
		r.add(file, "spawns", "a wait station has no agent to spawn helpers")
		return
	}
	stations := map[string]Station{}
	for _, s := range factory.Stations {
		stations[s.Name] = s
	}
	seen := map[string]bool{}
	for _, name := range station.Spawns {
		target, ok := stations[name]
		switch {
		case seen[name]:
			r.add(file, "spawns", name+" is listed more than once")
		case name == station.Name:
			r.add(file, "spawns", name+" spawns itself: list other stations")
		case !ok:
			r.add(file, "spawns", fmt.Sprintf("no station %s in factory %s", name, factory.Key))
		case target.IsWaitStation():
			r.add(file, "spawns", name+" is a wait station: it has no agent to spawn")
		}
		seen[name] = true
	}
}

// The CLIs a station's agent can run on.
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// RunsOn is the CLI the station's agent runs on: its provider, ProviderClaude when it sets none.
func (s Station) RunsOn() string {
	if s.Provider == "" {
		return ProviderClaude
	}
	return s.Provider
}

// checkProvider refuses an unknown provider, a writing tool on a codex station, and a provider on a wait station.
func (r *reader) checkProvider(file string, station Station) {
	if !station.ProviderSet && station.Provider == "" {
		return
	}
	if station.IsWaitStation() {
		r.add(file, "provider", "a wait station runs no agent, so provider does nothing")
		return
	}
	switch station.Provider {
	case ProviderClaude:
	case ProviderCodex:
		for _, tool := range []string{"Edit", "Write", "Bash"} {
			if station.lists(tool) {
				r.add(file, "provider", "provider codex runs read-only, so tools cannot list "+tool)
			}
		}
	default:
		r.add(file, "provider", "provider must be claude or codex, not "+station.Provider)
	}
}

// checkPostsAs refuses review_pr without posts_as, as the main token's login opened the PR and GitHub refuses
// that login's approve or request_changes review.
func (r *reader) checkPostsAs(file string, station Station) {
	if station.lists("review_pr") && station.PostsAs == "" {
		r.add(file, "posts_as", "review_pr needs posts_as: GitHub refuses an approve or request_changes review "+
			"from the login that opened the pull request, which the main token is")
	}
}

// checkPassed refuses a passed name of an exit's requires that is not a review station of the factory: only a review
// records a pass.
func (r *reader) checkPassed(file string, next Next, factory Factory) {
	for _, outcome := range slices.Sorted(maps.Keys(next.Requires)) {
		key := "next.requires.passed"
		if outcome != "" {
			key = "next." + outcome + ".requires.passed"
		}
		for _, name := range next.Requires[outcome].Passed {
			i := slices.IndexFunc(factory.Stations, func(s Station) bool { return s.Name == name })
			switch {
			case i < 0:
				r.add(file, key, fmt.Sprintf("passed names %s, which is no station of factory %s", name, factory.Key))
			case !factory.Stations[i].IsReviewStation():
				r.add(file, key, fmt.Sprintf("passed names %s, which is not a review station: it lists read_pr and "+
					"none of Edit, Write and Bash", name))
			}
		}
	}
}

// IsWaitStation reports whether the station only waits: it has waits_for and no prompt, so no agent runs there.
func (s Station) IsWaitStation() bool {
	return s.WaitsFor != "" && strings.TrimSpace(s.Prompt) == ""
}

// IsReviewStation reports whether the station reviews: an agent station that lists read_pr and none of Edit, Write
// and Bash, so it reads the PR and cannot change it.
func (s Station) IsReviewStation() bool {
	if s.IsWaitStation() || !s.lists("read_pr") {
		return false
	}
	return !s.lists("Edit") && !s.lists("Write") && !s.lists("Bash")
}

// Merges reports whether the station lists merge_pr.
func (s Station) Merges() bool {
	return s.lists("merge_pr")
}

func (s Station) lists(tool string) bool {
	return slices.ContainsFunc(s.Tools, func(t Tool) bool { return t.Name == tool })
}

// MergeStation returns the factory's station that lists merge_pr, false when none does.
func MergeStation(factory Factory) (Station, bool) {
	for _, station := range factory.Stations {
		if station.Merges() {
			return station, true
		}
	}
	return Station{}, false
}

// checkWorktree refuses a pushing tool on a station without a worktree tool, as it would have no branch to push.
func (r *reader) checkWorktree(file string, tools []Tool) {
	listed := map[string]bool{}
	for _, tool := range tools {
		listed[tool.Name] = true
	}
	if listed["Edit"] || listed["Write"] || listed["Bash"] {
		return
	}
	for _, name := range []string{"open_pr", "push_branch"} {
		if listed[name] {
			r.add(file, "tools", name+" needs a worktree: add Edit, Write or Bash")
		}
	}
}

// LabelNames is every GitHub label the definition's work items use, sorted, each once: a factory:<station> label
// per station, each trigger label, factory:done, and a factory:<key> label and the sub-issue done label per factory.
// Recreates labelNames of the Kotlin engine's LabelSuffixes.
func LabelNames(def Definition) []string {
	set := map[string]bool{"factory:done": true}
	for _, factory := range def.Factories {
		set["factory:"+factory.Key] = true
		set[factory.SubissueDone()] = true
		for _, station := range factory.Stations {
			set["factory:"+station.Name] = true
			if label := strings.TrimSpace(station.StartsOn.Label); label != "" {
				set[label] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// resolve follows a YAML alias to its anchored node, so a rule sees the value an alias stands for.
// isMergeKey reports whether key is a YAML merge key, which decoding takes only as a plain << written in place.
func isMergeKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.Value == "<<" && key.ShortTag() == "!!merge"
}

func resolve(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	return node
}

func isEmpty(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.ScalarNode:
		return node.Tag == "!!null" || strings.TrimSpace(node.Value) == ""
	case yaml.MappingNode:
		// Decode rather than count nodes, so merge keys such as `<<: {}` count by what they contribute.
		var m map[string]any
		return node.Decode(&m) == nil && len(m) == 0
	case yaml.SequenceNode:
		return len(node.Content) == 0
	case yaml.DocumentNode, yaml.AliasNode:
		fallthrough
	default:
		return false
	}
}

func mapValue(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if resolve(node.Content[i]).Value == key {
			return resolve(node.Content[i+1])
		}
	}
	return nil
}

// SplitFrontMatter splits a station file into its YAML front matter, between --- lines, and the text after it.
func SplitFrontMatter(data []byte) (front, body []byte, err error) {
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
