package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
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
	Approved        []string
	Passed          []string
	ThreadsAnswered bool
	ChecksPassed    bool
}

// PersonApprover is the name in approved that stands for the person rather than a configured identity or outside
// reviewer.
const PersonApprover = "person"

// ExitRequires returns the conditions on the exit of outcome, "" for the single exit, and nil when it has no requires.
func (n Next) ExitRequires(outcome string) *Requires {
	return n.Requires[outcome]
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
