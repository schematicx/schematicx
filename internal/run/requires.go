package run

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/schematicx/schematicx/internal/definition"
)

// unmetRequires is why finish through the exit of outcome ("" for the single exit) is refused: each condition of its
// requires that does not hold, or "" when all do or it has none. Only approved is evaluated; person is not yet. The
// error is only a failing store.
func (s ToolSet) unmetRequires(ctx context.Context, outcome string) (string, error) {
	requires := s.station.Next.ExitRequires(outcome)
	if requires == nil || len(requires.Approved) == 0 {
		return "", nil
	}
	verdicts, err := s.runner.Store.ReviewVerdicts(ctx, s.run.ID)
	if err != nil {
		return "", err
	}
	var unmet []string
	for _, name := range requires.Approved {
		if name == definition.PersonApprover {
			continue
		}
		switch verdicts[name] {
		case "approve":
		case "request_changes":
			unmet = append(unmet, fmt.Sprintf("- %s requested changes in its latest review", name))
		default:
			unmet = append(unmet, fmt.Sprintf("- %s has not approved", name))
		}
	}
	if len(unmet) == 0 {
		return "", nil
	}
	exit := "its exit"
	if outcome != "" {
		exit = fmt.Sprintf("the outcome `%s`", outcome)
	}
	text := fmt.Sprintf("cannot leave %s through %s yet, as it requires approvals that are missing:\n%s",
		stationTitle(s.station.Name), exit, strings.Join(unmet, "\n"))
	if others := otherOutcomeLines(s.station, outcome); others != "" {
		text += "\nThe other outcomes of " + s.station.Name + " are:\n" + others
	}
	return text, nil
}

// otherOutcomeLines lists each outcome of station but skip with the station it leads to, as outcomeLines does.
func otherOutcomeLines(station definition.Station, skip string) string {
	var lines []string
	for _, outcome := range slices.Sorted(maps.Keys(station.Next.Outcomes)) {
		if outcome != skip {
			lines = append(lines, outcomeLine(outcome, station.Next.Outcomes[outcome]))
		}
	}
	return strings.Join(lines, "\n")
}
