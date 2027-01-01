package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

func buildAndReview() factory.Definition {
	return factory.Definition{Factories: []factory.Factory{{
		Key:      "full",
		Stations: []factory.Station{{Name: "build"}, {Name: "review"}},
	}}}
}

func TestCheckJiraStatuses_RefusesAStationKeyNoFactoryHas(t *testing.T) {
	// Given a factory with build and review, and project ABC naming reviw
	def := buildAndReview()

	// When checking ABC's statuses
	problems := definition.CheckJiraStatuses(def, map[string][]string{"ABC": {"build", "reviw"}})

	// Then there is one problem naming the project and reviw
	want := definition.ProblemErrors{{
		Message: "jira's project ABC names station reviw in statuses, which no factory has: " +
			"use a station's key or end in config.yaml",
	}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestCheckJiraStatuses_TakesTheFactoriesStationsAndEnd(t *testing.T) {
	// Given a factory with build and review, and project ABC naming build, review and end
	def := buildAndReview()

	// When checking ABC's statuses
	problems := definition.CheckJiraStatuses(def, map[string][]string{"ABC": {"build", "review", "end"}})

	// Then there are no problems
	if len(problems) != 0 {
		t.Errorf("problems = %v, want none", problems)
	}
}
