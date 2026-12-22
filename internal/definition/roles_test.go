package definition_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
)

func tools(names ...string) []definition.Tool {
	out := make([]definition.Tool, 0, len(names))
	for _, name := range names {
		out = append(out, definition.Tool{Name: name})
	}
	return out
}

func TestIsReviewStation_IsAnAgentStationThatReadsThePRAndCannotWrite(t *testing.T) {
	cases := []struct {
		name    string
		station definition.Station
		want    bool
	}{
		{"read_pr with read tools", definition.Station{Prompt: "Review.", Tools: tools("read_pr", "Read", "Grep")}, true},
		{"read_pr alone", definition.Station{Prompt: "Review.", Tools: tools("read_pr")}, true},
		{"read_pr with Edit", definition.Station{Prompt: "Fix.", Tools: tools("read_pr", "Edit")}, false},
		{"read_pr with Write", definition.Station{Prompt: "Fix.", Tools: tools("read_pr", "Write")}, false},
		{"read_pr with Bash", definition.Station{Prompt: "Fix.", Tools: tools("read_pr", "Bash")}, false},
		{"read_pr with merge_pr", definition.Station{Prompt: "Merge.", Tools: tools("read_pr", "merge_pr")}, false},
		{"no read_pr", definition.Station{Prompt: "Look.", Tools: tools("Read", "Grep")}, false},
		{
			"a wait station",
			definition.Station{WaitsFor: "person_approval", Tools: tools("read_pr")},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given the station
			station := tc.station

			// When asking whether it is a review station
			got := station.IsReviewStation()

			// Then it answers whether it is an agent station with read_pr and none of Edit, Write and Bash
			if got != tc.want {
				t.Errorf("IsReviewStation = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMergeStation_IsTheStationThatListsMergePR(t *testing.T) {
	// Given a factory whose third station lists merge_pr
	factory := definition.Factory{Stations: []definition.Station{
		{Name: "build", Prompt: "B.", Tools: tools("Edit", "open_pr")},
		{Name: "review", Prompt: "R.", Tools: tools("read_pr")},
		{Name: "merge", Prompt: "M.", Tools: tools("read_pr", "merge_pr")},
	}}

	// When looking for its merge station
	got, ok := definition.MergeStation(factory)

	// Then it is the merge station
	if !ok || got.Name != "merge" {
		t.Errorf("MergeStation = %q, %v; want merge, true", got.Name, ok)
	}
}

func TestMergeStation_IsNoneWhenNoStationListsMergePR(t *testing.T) {
	// Given a factory without merge_pr
	factory := definition.Factory{Stations: []definition.Station{
		{Name: "build", Prompt: "B.", Tools: tools("Edit", "open_pr")},
	}}

	// When looking for its merge station
	_, ok := definition.MergeStation(factory)

	// Then there is none
	if ok {
		t.Error("MergeStation found a station, want none")
	}
}
