package definition

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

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
	return mergedValue(node, "to") != nil || mergedValue(node, "requires") != nil
}

// mergedPairs returns the key and value nodes of the mapping node, with the keys its YAML merge keys bring in, as
// decoding reads them: a key written in the map wins over a merged one, and an earlier merged map over a later one.
// A map merged through an alias cycle is read once.
func mergedPairs(node *yaml.Node) [][2]*yaml.Node {
	var pairs [][2]*yaml.Node
	seen := map[string]bool{}
	visited := map[*yaml.Node]bool{}
	var walk func(m *yaml.Node)
	walk = func(m *yaml.Node) {
		if visited[m] {
			return
		}
		visited[m] = true
		var merges []*yaml.Node
		for i := 0; i+1 < len(m.Content); i += 2 {
			if isMergeKey(m.Content[i]) {
				merges = append(merges, resolve(m.Content[i+1]))
				continue
			}
			if key := resolve(m.Content[i]).Value; !seen[key] {
				seen[key] = true
				pairs = append(pairs, [2]*yaml.Node{m.Content[i], m.Content[i+1]})
			}
		}
		for _, value := range merges {
			merged := []*yaml.Node{value}
			if value.Kind == yaml.SequenceNode {
				merged = value.Content
			}
			for _, sub := range merged {
				if sub = resolve(sub); sub.Kind == yaml.MappingNode {
					walk(sub)
				}
			}
		}
	}
	walk(node)
	return pairs
}

// mergedValue is the value of key in the mapping node, also when a merge key brings it in; nil when it is absent.
func mergedValue(node *yaml.Node, key string) *yaml.Node {
	for _, pair := range mergedPairs(node) {
		if resolve(pair[0]).Value == key {
			return resolve(pair[1])
		}
	}
	return nil
}

// checkMergedKeys is checkKeys for a map whose merge keys decoding follows, so a merged key is checked like one
// written in place.
func (r *reader) checkMergedKeys(file string, node *yaml.Node, allowed keys, prefix string) {
	for _, pair := range mergedPairs(node) {
		keyNode, value := resolve(pair[0]), resolve(pair[1])
		if keyNode.ShortTag() != "!!str" {
			r.add(file, prefix+keyNode.Value, fmt.Sprintf("a key is a plain string, not %s", keyNode.ShortTag()))
			continue
		}
		below, ok := allowed[keyNode.Value]
		if !ok {
			r.add(file, prefix+keyNode.Value, "unknown key")
			continue
		}
		if below != nil && value.Kind == yaml.MappingNode {
			r.checkMergedKeys(file, value, below, prefix+keyNode.Value+".")
		}
	}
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

// checkNext refuses an exit that names no station, and one written as a map that has an unknown key.
func (r *reader) checkNext(file string, next *yaml.Node) {
	if next == nil || next.Kind != yaml.MappingNode {
		return
	}
	if isExitMap(next) {
		if namesOutcomes(next) {
			r.add(file, "next", "next with to or requires is one exit, so to and requires are no outcome names: "+
				"rename the outcome called to or requires")
		}
		r.checkExit(file, "next", next)
		return
	}
	r.checkOutcomes(file, next, map[string]bool{}, map[*yaml.Node]bool{})
}

// namesOutcomes reports whether an exit map reads as outcomes instead: it has a key besides to and requires, a to
// that is a map or a requires that is a name.
func namesOutcomes(exitMap *yaml.Node) bool {
	for _, pair := range mergedPairs(exitMap) {
		key, value := resolve(pair[0]), resolve(pair[1])
		switch {
		case key.Value == "to" && value.Kind == yaml.MappingNode,
			key.Value == "requires" && value.Kind == yaml.ScalarNode && !isEmpty(value),
			key.Value != "to" && key.Value != "requires":
			return true
		}
	}
	return false
}

// outcomeKeys adds to names the outcomes outcomes sets, also those its merge keys bring in.
func outcomeKeys(outcomes *yaml.Node, visited map[*yaml.Node]bool, names map[string]bool) {
	if visited[outcomes] {
		return
	}
	visited[outcomes] = true
	for i := 0; i+1 < len(outcomes.Content); i += 2 {
		if !isMergeKey(outcomes.Content[i]) {
			names[resolve(outcomes.Content[i]).Value] = true
			continue
		}
		value := resolve(outcomes.Content[i+1])
		merged := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			merged = value.Content
		}
		for _, m := range merged {
			if m = resolve(m); m.Kind == yaml.MappingNode {
				outcomeKeys(m, visited, names)
			}
		}
	}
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
			// In a merge sequence an earlier map's outcome wins over a later one's, as in YAML.
			earlier := maps.Clone(own)
			for _, m := range merged {
				if m = resolve(m); m.Kind == yaml.MappingNode {
					r.checkOutcomes(file, m, earlier, visited)
					outcomeKeys(m, map[*yaml.Node]bool{}, earlier)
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
	r.checkMergedKeys(file, node, exitKeys, key+".")
	if to := mergedValue(node, "to"); to == nil || isEmpty(to) {
		r.add(file, key+".to", "an exit written as a map needs to: the station it leads to")
	}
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

// checkPassed refuses a passed name of an exit's requires that is not a review station of the factory, or that is a
// merge station no station spawns or without a pass outcome: only a review records a pass, and at a merge station
// only a spawned run that finishes with outcome pass.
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
			case factory.Stations[i].Merges() && !slices.ContainsFunc(factory.Stations, func(s Station) bool {
				return slices.Contains(s.Spawns, name)
			}):
				r.add(file, key, fmt.Sprintf("passed names %s, a merge station that no station spawns: only a spawned "+
					"run at a merge station records a pass, so the exit could never be taken", name))
			case factory.Stations[i].Merges() && factory.Stations[i].Next.Outcomes["pass"] == "":
				r.add(file, key, fmt.Sprintf("passed names %s, a merge station without a pass outcome: only a run "+
					"at a merge station that finishes with outcome pass records a pass, so the exit could never be "+
					"taken", name))
			}
		}
	}
}

// resolve follows a YAML alias to its anchored node, so a rule sees the value an alias stands for.
// isMergeKey reports whether key is a YAML merge key, which decoding takes only as a plain << written in place.
func isMergeKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.Value == "<<" && key.ShortTag() == "!!merge"
}
