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

	"github.com/schematicx/schematicx/internal/factory"
)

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
		"spawn_limits":        {"depth": nil, "waiting": nil, "total": nil},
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
		"priority":   nil,
		"skip": {
			"when": {"approved": nil, "passed": nil, "threads_answered": nil, "checks_passed": nil},
			"to":   nil,
		},
	}
	toolSettingKeys = keys{"max_open": nil, "approval": nil, "into": nil}
	exitKeys        = keys{
		"to":       nil,
		"requires": {"approved": nil, "passed": nil, "threads_answered": nil, "checks_passed": nil},
	}

	requiredFactoryKeys = []string{"name", "letter", "color"}
	requiredStationKeys = []string{"next"}
)

var kebabCase = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Read loads every factory under dir/factories. A fault in the definition files comes back as a ProblemErrors error
// holding every fault across all files; any other error means the folder itself could not be read.
func Read(dir string) (factory.Definition, error) {
	factoriesDir := filepath.Join(dir, "factories")
	entries, err := os.ReadDir(factoriesDir)
	if err != nil {
		return factory.Definition{}, fmt.Errorf("read definition %s: %w", dir, err)
	}
	r := reader{dir: dir}
	var def factory.Definition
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
	// written is each station file's front matter as written, by its file.
	written map[string]fileStation
}

func (r *reader) add(file, key, message string) {
	r.problems = append(r.problems, Problem{File: file, Key: key, Message: message})
}

func (r *reader) readFactory(key string) factory.Factory {
	rel := "factories/" + key
	if !kebabCase.MatchString(key) {
		r.add(rel, key, "factory folder name is not lowercase kebab-case")
	}
	dir := filepath.Join(r.dir, filepath.FromSlash(rel))

	var written fileFactory
	file := rel + "/factory.yaml"
	data, err := os.ReadFile(filepath.Join(dir, "factory.yaml")) //nolint:gosec // the path is under the definition folder Read was given: the operator's, or an edit's temp copy
	if err != nil {
		r.add(file, "", fmt.Sprintf("read factory: %v", err))
	} else {
		root := r.decode(file, data, factoryKeys, requiredFactoryKeys, &written)
		// Decoding reads a blank spawn_limits as one left out, which would quietly put back the defaults.
		if root != nil && isBlank(mapValue(root, "spawn_limits")) {
			r.add(file, "spawn_limits", "spawn_limits is empty; it must be a map of depth, waiting and total")
		}
	}
	f := written.factory(key)
	f.SubissueDoneLabel = f.SubissueDone()
	f.SpawnLimits = factory.SpawnLimits{
		Depth:   r.spawnLimit(file, "depth", written.SpawnLimits.Depth),
		Waiting: r.spawnLimit(file, "waiting", written.SpawnLimits.Waiting),
		Total:   r.spawnLimit(file, "total", written.SpawnLimits.Total),
	}

	summary, err := os.ReadFile(filepath.Join(dir, "pr-summary.md")) //nolint:gosec // the path is under the definition folder Read was given: the operator's, or an edit's temp copy
	switch {
	case err == nil:
		f.PRSummary = string(summary)
	case !errors.Is(err, os.ErrNotExist):
		r.add(rel+"/pr-summary.md", "", fmt.Sprintf("read pr summary: %v", err))
	}

	entries, err := os.ReadDir(filepath.Join(dir, "stations"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.add(rel+"/stations", "", fmt.Sprintf("list stations: %v", err))
		return f
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, "stations", entry.Name())
		f.Stations = append(f.Stations, r.readStation(rel+"/stations/"+entry.Name(), path))
	}
	return f
}

// spawnLimit is spawn_limits.key as written in node: 0 when left out, factory.NoSpawnLimit for none, or a whole number
// of at least 1; anything else is refused and left out.
func (r *reader) spawnLimit(file, key string, node yaml.Node) factory.SpawnLimit {
	value := resolve(&node)
	if value.Kind == 0 {
		return 0
	}
	if value.ShortTag() == "!!str" && value.Value == "none" {
		return factory.NoSpawnLimit
	}
	var n int
	if value.ShortTag() == "!!int" && value.Decode(&n) == nil && n >= 1 {
		return factory.SpawnLimit(n)
	}
	r.add(file, "spawn_limits."+key, fmt.Sprintf(
		"spawn_limits.%s is %s; it must be a whole number of at least 1 or none", key, describeValue(value)))
	return 0
}

// describeValue is node as a refusal names it: a scalar's text, or what kind of value it is when it has none.
func describeValue(node *yaml.Node) string {
	switch {
	case node.Kind == yaml.SequenceNode:
		return "a list"
	case node.Kind == yaml.MappingNode:
		return "a map"
	case node.ShortTag() == "!!null" || strings.TrimSpace(node.Value) == "":
		return "empty"
	}
	return node.Value
}

func (r *reader) readStation(file, path string) factory.Station {
	name := strings.TrimSuffix(filepath.Base(path), ".md")
	if !kebabCase.MatchString(name) {
		r.add(file, name, "station file name is not lowercase kebab-case")
	}
	data, err := os.ReadFile(path) //nolint:gosec // the path is a station file listed in the definition folder Read was given
	if err != nil {
		r.add(file, "", fmt.Sprintf("read station: %v", err))
		return factory.Station{Name: name}
	}
	front, body, err := SplitFrontMatter(data)
	if err != nil {
		r.add(file, "", err.Error())
		return factory.Station{Name: name}
	}
	var written fileStation
	if root := r.decode(file, front, stationKeys, requiredStationKeys, &written); root != nil {
		written.ProviderSet = mapValue(root, "provider") != nil
		written.SkipSet = mapValue(root, "skip") != nil
		if mapValue(root, "context") != nil {
			r.checkContext(file, written.Context)
		}
		r.checkNext(file, mapValue(root, "next"))
		if priority := mapValue(root, "priority"); priority != nil && priority.ShortTag() == "!!float" {
			// Decoding a float into an int truncates it without an error.
			r.add(file, "priority", fmt.Sprintf("priority %s is not a whole number", priority.Value))
		}
	}
	if r.written == nil {
		r.written = map[string]fileStation{}
	}
	r.written[file] = written
	return written.station(name, string(body))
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
		switch {
		case below == nil || value.Kind != yaml.MappingNode:
		case prefix == "" && key == "skip":
			// Decoding follows merge keys in skip as in an exit, whose conditions skip.when shares.
			r.checkMergedKeys(file, value, below, key+".")
		default:
			r.checkKeys(file, value, below, prefix+key+".")
		}
	}
}

// checkConsistency runs the rules that span files, as the Kotlin engine's ValidateDefinition did.
func (r *reader) checkConsistency(def factory.Definition) {
	letters := map[string]string{}
	for _, f := range def.Factories {
		rel := "factories/" + f.Key
		if f.Letter != "" {
			// References show the letter in upper case (factory.Ref), so g and G would both make G-1.
			letter := strings.ToUpper(f.Letter)
			if other, ok := letters[letter]; ok {
				r.add(rel+"/factory.yaml", "letter", fmt.Sprintf("letter %s is also used by factory %s", f.Letter, other))
			} else {
				letters[letter] = f.Key
			}
		}
		r.checkFactory(rel, f)
	}
}

func (r *reader) checkFactory(rel string, f factory.Factory) {
	names := map[string]bool{"end": true}
	for _, station := range f.Stations {
		names[station.Name] = true
	}
	labels := map[string]string{}
	started := false
	for _, station := range f.Stations {
		file := rel + "/stations/" + station.Name + ".md"
		if station.Next.Station != "" && !names[station.Next.Station] {
			r.add(file, "next", fmt.Sprintf("no station %s in factory %s", station.Next.Station, f.Key))
		}
		outcomes := make([]string, 0, len(station.Next.Outcomes))
		for outcome := range station.Next.Outcomes {
			outcomes = append(outcomes, outcome)
		}
		sort.Strings(outcomes)
		for _, outcome := range outcomes {
			// checkNext refuses an exit that names no station.
			if target := station.Next.Outcomes[outcome]; target != "" && !names[target] {
				r.add(file, "next."+outcome, fmt.Sprintf("no station %s in factory %s", target, f.Key))
			}
		}
		r.checkWorktree(file, station.Tools)
		r.checkMCPTools(file, station.Tools)
		r.checkWaits(file, station)
		r.checkSpawns(file, station, f)
		r.checkProvider(file, station, r.written[file])
		r.checkPostsAs(file, station)
		if station.Priority < 0 {
			r.add(file, "priority", fmt.Sprintf("priority %d is negative, it is a whole number 0 or higher", station.Priority))
		}
		if int64(station.Priority) > factory.MaxPriority {
			r.add(file, "priority", fmt.Sprintf("priority %d is above the largest, %d", station.Priority, factory.MaxPriority))
		}
		keys, requires := conditions(station)
		for i, key := range keys {
			r.checkPassed(file, key, requires[i], f)
		}
		r.checkSkip(file, r.written[file], names, f.Key)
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
	r.checkMergeRequires(rel, f)
	r.checkSkipCircles(rel, f)
	r.checkRepoBeforeBuild(rel, f)
}

// checkRepoBeforeBuild refuses a factory where a work item started by hand, which has no repo yet, can reach or spawn
// at a station that needs one before it leaves a station listing set_repo. A station listing set_repo and needing a
// repo itself is refused too, as its run starts before set_repo is called. A label or schedule start always carries a
// repo, and checkWaits refuses any start at a wait station.
func (r *reader) checkRepoBeforeBuild(rel string, f factory.Factory) {
	stations := map[string]factory.Station{}
	for _, station := range f.Stations {
		stations[station.Name] = station
	}
	for _, start := range f.Stations {
		if !start.StartsOn.Manual || start.IsWaitStation() {
			continue
		}
		from := map[string]string{start.Name: ""}
		queue := []string{start.Name}
		for len(queue) > 0 {
			station, ok := stations[queue[0]]
			queue = queue[1:]
			if !ok {
				continue
			}
			if station.NeedsRepo() {
				r.addRepoBeforeBuild(rel, start.Name, station.Name, pathTo(from, station.Name))
				continue
			}
			if station.Lists("set_repo") {
				continue
			}
			r.checkSpawnsBeforeSetRepo(rel, start.Name, f.SpawnDepth(), stations, station, pathTo(from, station.Name))
			// Skips are not followed: skip conditions read a PR or a review's pass, which need the repo.
			for _, target := range exitsOf(station) {
				if _, seen := from[target]; !seen {
					from[target] = station.Name
					queue = append(queue, target)
				}
			}
		}
	}
}

// checkSpawnsBeforeSetRepo refuses a spawn by station, reached by path, at a station that needs a repo, down to depth
// levels below the main line. A spawned station listing set_repo stops the walk below it, as its agent can set the
// repo before it spawns. The walk is breadth first and visits each station once, at its shortest depth: a deeper visit
// can spawn nothing a shallower one can't, and following every way would take factorial time on a dense graph.
func (r *reader) checkSpawnsBeforeSetRepo(
	rel, start string, depth factory.SpawnLimit, stations map[string]factory.Station, station factory.Station,
	path string,
) {
	type visit struct {
		station factory.Station
		level   int
	}
	// spawnedBy holds each station's spawner on its shortest way, so the way is put together only when it is refused.
	spawnedBy := map[string]string{station.Name: ""}
	way := func(spawned string) string {
		var names []string
		for at := spawned; at != station.Name; at = spawnedBy[at] {
			names = append(names, at)
		}
		slices.Reverse(names)
		return path + " spawning " + strings.Join(names, " spawning ")
	}
	queue := []visit{{station: station, level: 0}}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, spawned := range at.station.Spawns {
			target, ok := stations[spawned]
			if _, seen := spawnedBy[spawned]; !ok || seen {
				continue
			}
			spawnedBy[spawned] = at.station.Name
			switch {
			case target.NeedsRepo():
				r.addRepoBeforeBuild(rel, start, spawned, way(spawned))
			case !target.Lists("set_repo") && !depth.Reached(at.level+1):
				queue = append(queue, visit{station: target, level: at.level + 1})
			}
		}
	}
}

func (r *reader) addRepoBeforeBuild(rel, start, station, path string) {
	r.add(rel+"/stations/"+start+".md", "starts_on.manual", fmt.Sprintf(
		"a work item started by hand has no repo, and reaches %s, which needs one, by %s before any station "+
			"listing set_repo: list set_repo on a station before it", station, path))
}

// exitsOf are the stations station's exits lead to, in outcome order.
func exitsOf(station factory.Station) []string {
	var targets []string
	if station.Next.Station != "" {
		targets = append(targets, station.Next.Station)
	}
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		targets = append(targets, station.Next.Outcomes[outcome])
	}
	return targets
}

// pathTo is the way to station through from, which maps each station to the one before it, "" for the start.
func pathTo(from map[string]string, station string) string {
	path := []string{station}
	for at := from[station]; at != ""; at = from[at] {
		path = append([]string{at}, path...)
	}
	return strings.Join(path, " → ")
}

// checkSkip refuses a skip the engine cannot follow: one without conditions or without a station to lead to.
func (r *reader) checkSkip(file string, written fileStation, names map[string]bool, factoryKey string) {
	skip := written.Skip
	if skip == nil && written.SkipSet {
		// A bare or null skip: decodes to no skip, which would hide its missing when and to.
		skip = &fileSkip{}
	}
	if skip == nil {
		return
	}
	if when := skip.When; when == nil ||
		len(when.Approved) == 0 && len(when.Passed) == 0 && !when.ThreadsAnswered && !when.ChecksPassed {
		r.add(file, "skip.when", "a skip needs when: the conditions under which the station is passed over")
	}
	switch {
	case skip.To == "":
		r.add(file, "skip.to", "a skip needs to: the station the work item goes on to")
	case skip.To == "end":
		r.add(file, "skip.to", "a skip leads to a station, not to end")
	case !names[skip.To]:
		r.add(file, "skip.to", fmt.Sprintf("no station %s in factory %s", skip.To, factoryKey))
	}
}

// checkSkipCircles refuses skips that lead round in a circle, once on each station file of the circle.
func (r *reader) checkSkipCircles(rel string, f factory.Factory) {
	skipTo := map[string]string{}
	for _, station := range f.Stations {
		if station.Skip != nil && station.Skip.To != "" {
			skipTo[station.Name] = station.Skip.To
		}
	}
	seen := map[string]bool{}
	for _, station := range f.Stations {
		var path []string
		for name := station.Name; name != "" && !seen[name]; name = skipTo[name] {
			if i := slices.Index(path, name); i >= 0 {
				circle := append(slices.Clone(path[i:]), name)
				message := "skip leads round in a circle: " + strings.Join(circle, " → ")
				for _, member := range path[i:] {
					r.add(rel+"/stations/"+member+".md", "skip.to", message)
				}
				break
			}
			path = append(path, name)
		}
		for _, name := range path {
			seen[name] = true
		}
	}
}

const (
	minScheduleGap  = 5 * time.Minute
	scheduleGapRuns = 500
)

var scheduleGapStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// scheduleProblem says what is wrong with a schedule, or "" when it is fine. Recreates Schedule.parse of the Kotlin
// engine: the gap is checked over a fixed window in UTC, so the verdict does not depend on the day check runs.
func scheduleProblem(text string) string {
	cron, err := factory.Parse(text)
	switch {
	case errors.Is(err, factory.ErrShape):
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
func CheckRepos(def factory.Definition, served []string) ProblemErrors {
	var problems ProblemErrors
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			for _, repo := range station.StartsOn.Repos {
				if !slices.ContainsFunc(served, func(s string) bool { return strings.EqualFold(s, strings.TrimSpace(repo)) }) {
					problems = append(problems, Problem{
						File:    "factories/" + f.Key + "/stations/" + station.Name + ".md",
						Key:     "starts_on.repos",
						Message: fmt.Sprintf("repo %s is not served: add it to repos in config.yaml", repo),
					})
				}
			}
		}
	}
	return problems
}

// CheckIdentities refuses a posts_as naming an identity that is not among identities, the names config.yaml or a
// gateway's gateway.yaml gives, and an approved name of an exit's requires or a skip's when that is neither person nor among identities or
// outsideReviewers.
func CheckIdentities(def factory.Definition, identities, outsideReviewers []string) ProblemErrors {
	var problems ProblemErrors
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			file := "factories/" + f.Key + "/stations/" + station.Name + ".md"
			if station.PostsAs != "" && !slices.Contains(identities, station.PostsAs) {
				problems = append(problems, Problem{
					File: file,
					Key:  "posts_as",
					Message: fmt.Sprintf("station %s of factory %s posts as identity %s, which no identities setting "+
						"names: add it to identities in config.yaml, or in gateway.yaml when schematicx gateway start "+
						"holds the keys", station.Name, f.Key, station.PostsAs),
				})
			}
			keys, requires := conditions(station)
			for i, key := range keys {
				problems = append(problems, checkApprovers(file, key, requires[i], identities, outsideReviewers)...)
			}
		}
	}
	return problems
}

// CheckMCPServers refuses a station tool written <server>/<tool> whose server is not among servers, the MCP server names
// config.yaml gives, naming each such server once per station.
func CheckMCPServers(def factory.Definition, servers []string) ProblemErrors {
	var problems ProblemErrors
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			named := map[string]bool{}
			for _, tool := range station.Tools {
				server, _, ok := tool.MCPServer()
				if !ok || named[server] || slices.Contains(servers, server) {
					continue
				}
				named[server] = true
				problems = append(problems, Problem{
					File: "factories/" + f.Key + "/stations/" + station.Name + ".md",
					Key:  "tools",
					Message: fmt.Sprintf("station %s of factory %s uses tools of MCP server %s, which config.yaml does "+
						"not name: add it to mcp_servers in config.yaml", station.Name, f.Key, server),
				})
			}
		}
	}
	return problems
}

// CheckJiraStatuses refuses a station key of a Jira project's statuses that no factory of def has as a station and that
// is not end, since a ticket would never move to it; projects is each project key's station keys.
func CheckJiraStatuses(def factory.Definition, projects map[string][]string) ProblemErrors {
	stations := map[string]bool{factory.End: true}
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			stations[station.Name] = true
		}
	}
	var problems ProblemErrors
	for _, project := range slices.Sorted(maps.Keys(projects)) {
		for _, key := range slices.Sorted(slices.Values(projects[project])) {
			if stations[key] {
				continue
			}
			problems = append(problems, Problem{
				Message: fmt.Sprintf("jira's project %s names station %s in statuses, which no factory has: "+
					"use a station's key or end in config.yaml", project, key),
			})
		}
	}
	return problems
}

// StationsUsingMCPServer gives the stations whose tools name MCP server server, each once as <factory key>/<station
// name>, in the definition's order.
func StationsUsingMCPServer(def factory.Definition, server string) []string {
	var stations []string
	for _, f := range def.Factories {
		for _, station := range f.Stations {
			if slices.ContainsFunc(station.Tools, func(tool factory.Tool) bool {
				name, _, ok := tool.MCPServer()
				return ok && name == server
			}) {
				stations = append(stations, f.Key+"/"+station.Name)
			}
		}
	}
	return stations
}

var (
	implementedWaits = []string{"pr_merged", "person_approval", "person_reply"}
	deferredWaits    = []string{"spec_pr_merged", "spec_pr_approved"}
)

// checkWaits refuses a waits_for value the engine cannot wait for, and a wait station that carries agent settings.
// Recreates the WAITS_FOR rules of the Kotlin engine's FactoryDefinition.
func (r *reader) checkWaits(file string, station factory.Station) {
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
	if !station.StartsOn.IsZero() {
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
func (r *reader) checkSpawns(file string, station factory.Station, f factory.Factory) {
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
	stations := map[string]factory.Station{}
	for _, s := range f.Stations {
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
			r.add(file, "spawns", fmt.Sprintf("no station %s in factory %s", name, f.Key))
		case target.IsWaitStation():
			r.add(file, "spawns", name+" is a wait station: it has no agent to spawn")
		}
		seen[name] = true
	}
}

// checkProvider refuses an unknown provider, a writing tool on a codex station, and a provider on a wait station.
func (r *reader) checkProvider(file string, station factory.Station, written fileStation) {
	if !written.ProviderSet && station.Provider == "" {
		return
	}
	if station.IsWaitStation() {
		r.add(file, "provider", "a wait station runs no agent, so provider does nothing")
		return
	}
	switch station.Provider {
	case factory.ProviderClaude:
	case factory.ProviderCodex:
		for _, tool := range []string{"Edit", "Write", "Bash"} {
			if station.Lists(tool) {
				r.add(file, "provider", "provider codex runs read-only, so tools cannot list "+tool)
			}
		}
	default:
		r.add(file, "provider", "provider must be claude or codex, not "+station.Provider)
	}
}

// checkContext refuses a context other than fresh and resume, an empty one included, so a typo does not run as fresh.
func (r *reader) checkContext(file, context string) {
	if context != "fresh" && context != "resume" {
		r.add(file, "context", "context must be fresh or resume, not "+context)
	}
}

// checkPostsAs refuses review_pr without posts_as, as the main token's login opened the PR and GitHub refuses
// that login's approve or request_changes review.
func (r *reader) checkPostsAs(file string, station factory.Station) {
	if station.Lists("review_pr") && station.PostsAs == "" {
		r.add(file, "posts_as", "review_pr needs posts_as: GitHub refuses an approve or request_changes review "+
			"from the login that opened the pull request, which the main token is")
	}
}

// checkWorktree refuses a pushing tool on a station without a worktree tool, as it would have no branch to push.
func (r *reader) checkWorktree(file string, tools []factory.Tool) {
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

// checkMCPTools refuses a <server>/<tool> tool missing either part or naming a server no config.yaml could name, and
// settings on it, as only create_issue has any.
func (r *reader) checkMCPTools(file string, tools []factory.Tool) {
	for _, tool := range tools {
		server, name, ok := tool.MCPServer()
		switch {
		case !ok:
		case server == "":
			r.add(file, "tools", "tool "+tool.Name+" names no MCP server before the slash: write <server>/<tool>")
		case name == "":
			r.add(file, "tools", fmt.Sprintf("tool %s names no tool after the slash: write %s/<tool>, or %s/* for all its "+
				"tools", tool.Name, server, server))
		case !factory.IsMCPServerName(server):
			r.add(file, "tools", fmt.Sprintf("tool %s: MCP server name %s may hold only letters, digits and hyphens",
				tool.Name, server))
		case tool.Settings != factory.ToolSettings{}:
			r.add(file, "tools", fmt.Sprintf("tool %s of MCP server %s takes no settings: max_open, approval and into "+
				"are for create_issue", tool.Name, server))
		}
	}
}

// LabelNames is every GitHub label the definition's work items use, sorted, each once: a factory:<station> label
// per station, each trigger label, factory:done, and a factory:<key> label and the sub-issue done label per factory.
// Recreates labelNames of the Kotlin engine's LabelSuffixes.
func LabelNames(def factory.Definition) []string {
	set := map[string]bool{"factory:done": true}
	for _, f := range def.Factories {
		set["factory:"+f.Key] = true
		set[f.SubissueDone()] = true
		for _, station := range f.Stations {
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

// isBlank reports whether node is a value written as nothing or null; false for a node left out.
func isBlank(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && isEmpty(node)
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
