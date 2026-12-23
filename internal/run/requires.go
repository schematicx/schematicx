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
// requires that does not hold, or "" when all do or it has none. Approved and passed are evaluated; person,
// threads_answered and checks_passed are not yet. The error is only a failing store.
func (s ToolSet) unmetRequires(ctx context.Context, outcome string) (string, error) {
	requires := s.station.Next.ExitRequires(outcome)
	if requires == nil {
		return "", nil
	}
	unmet, err := s.unmetApprovals(ctx, requires.Approved)
	if err != nil {
		return "", err
	}
	unpassed, err := s.unmetPasses(ctx, requires.Passed)
	if err != nil {
		return "", err
	}
	unmet = append(unmet, unpassed...)
	if len(unmet) == 0 {
		return "", nil
	}
	exit := "its exit"
	if outcome != "" {
		exit = fmt.Sprintf("the outcome `%s`", outcome)
	}
	text := fmt.Sprintf("cannot leave %s through %s yet, as conditions it requires are not met:\n%s",
		stationTitle(s.station.Name), exit, strings.Join(unmet, "\n"))
	if others := otherOutcomeLines(s.station, outcome); others != "" {
		text += "\nThe other outcomes of " + s.station.Name + " are:\n" + others
	}
	return text, nil
}

// unmetApprovals is a line for each name of approved, but person, whose latest review did not approve.
func (s ToolSet) unmetApprovals(ctx context.Context, approved []string) ([]string, error) {
	if len(approved) == 0 {
		return nil, nil
	}
	verdicts, err := s.runner.Store.ReviewVerdicts(ctx, s.run.ID)
	if err != nil {
		return nil, err
	}
	var unmet []string
	for _, name := range approved {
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
	return unmet, nil
}

// unmetPasses is a line for each review station of passed whose latest finished review, spawned or on the main line,
// recorded no reviewed head: there is none, or it sent the work item back. The head it passed may since have moved.
func (s ToolSet) unmetPasses(ctx context.Context, passed []string) ([]string, error) {
	if len(passed) == 0 {
		return nil, nil
	}
	runs, err := s.runner.Store.Runs(ctx, s.run.Letter, s.run.Number)
	if err != nil {
		return nil, err
	}
	var unmet []string
	for _, name := range passed {
		latest, ok := LatestReview(runs, func(r Run) bool {
			if r.Station != name {
				return false
			}
			_, st, ok := s.runner.findStation(s.run.Factory, r.Station)
			return ok && IsReview(st, r)
		})
		switch {
		case !ok:
			unmet = append(unmet, fmt.Sprintf("- %s has not finished a review", name))
		case latest.Finish.ReviewedHead == "":
			unmet = append(unmet, fmt.Sprintf("- %s did not pass in its latest review", name))
		}
	}
	return unmet, nil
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
