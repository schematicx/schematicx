package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestEdges_DrawTheLinesBetweenStations(t *testing.T) {
	tests := []struct {
		name     string
		stations []definition.Station
		want     []definition.Edge
	}{
		{
			name: "one edge per outcome carrying its name, in outcome order",
			stations: []definition.Station{
				{
					Name: "review", StartsOn: definition.StartsOn{Label: "ready"},
					Next: definition.Next{Outcomes: map[string]string{"pass": "merge", "changes": "build"}},
				},
				{Name: "build", Next: definition.Next{Station: "review"}},
				{Name: "merge", Next: definition.Next{Station: "end"}},
			},
			want: []definition.Edge{
				{From: "review", To: "build", Outcome: "changes", Kind: definition.EdgeNext},
				{From: "review", To: "merge", Outcome: "pass", Kind: definition.EdgeNext},
				{From: "build", To: "review", Kind: definition.EdgeNext},
				{From: "merge", To: "end", Kind: definition.EdgeNext},
			},
		},
		{
			name: "two outcomes sharing a target are both kept",
			stations: []definition.Station{
				{
					Name: "check", StartsOn: definition.StartsOn{Label: "ready"},
					Next: definition.Next{Outcomes: map[string]string{"ok": "end", "skipped": "end"}},
				},
			},
			want: []definition.Edge{
				{From: "check", To: "end", Outcome: "ok", Kind: definition.EdgeNext},
				{From: "check", To: "end", Outcome: "skipped", Kind: definition.EdgeNext},
			},
		},
		{
			name: "a single exit has no outcome",
			stations: []definition.Station{
				{Name: "triage", StartsOn: definition.StartsOn{Label: "ready"}, Next: definition.Next{Station: "build"}},
				{Name: "build", Next: definition.Next{Station: "end"}},
			},
			want: []definition.Edge{
				{From: "triage", To: "build", Kind: definition.EdgeNext},
				{From: "build", To: "end", Kind: definition.EdgeNext},
			},
		},
		{
			name: "a scheduled station keeps its edge",
			stations: []definition.Station{
				{
					Name: "sweep", StartsOn: definition.StartsOn{Schedule: "every day at 07:00"},
					Next: definition.Next{Station: "end"},
				},
			},
			want: []definition.Edge{{From: "sweep", To: "end", Kind: definition.EdgeNext}},
		},
		{
			name: "spawns give one spawn edge each and a spawn-only station's next is left out",
			stations: []definition.Station{
				{
					Name: "build", StartsOn: definition.StartsOn{Label: "ready"}, Spawns: []string{"implement", "test"},
					Next: definition.Next{Station: "end"},
				},
				{Name: "implement", Next: definition.Next{Station: "end"}},
				{Name: "test", Next: definition.Next{Outcomes: map[string]string{"pass": "end"}}},
			},
			want: []definition.Edge{
				{From: "build", To: "end", Kind: definition.EdgeNext},
				{From: "build", To: "implement", Kind: definition.EdgeSpawn},
				{From: "build", To: "test", Kind: definition.EdgeSpawn},
			},
		},
		{
			name: "a spawned station that a next also leads to keeps its next",
			stations: []definition.Station{
				{
					Name: "build", StartsOn: definition.StartsOn{Label: "ready"}, Spawns: []string{"fix"},
					Next: definition.Next{Station: "fix"},
				},
				{Name: "fix", Next: definition.Next{Station: "end"}},
			},
			want: []definition.Edge{
				{From: "build", To: "fix", Kind: definition.EdgeNext},
				{From: "build", To: "fix", Kind: definition.EdgeSpawn},
				{From: "fix", To: "end", Kind: definition.EdgeNext},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a factory with the stations
			factory := definition.Factory{Key: "gizmo", Stations: tt.stations}

			// When drawing its edges
			got := factory.Edges()

			// Then they are the expected edges in station order
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Edges() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestKind_IsWaitForAWaitStationAndAgentOtherwise(t *testing.T) {
	tests := []struct {
		name    string
		station definition.Station
		want    string
	}{
		{"waits without a prompt", definition.Station{Name: "ci", WaitsFor: "checks"}, definition.KindWait},
		{"waits with a prompt", definition.Station{Name: "fix", WaitsFor: "checks", Prompt: "Fix it."}, definition.KindAgent},
		{"has a prompt", definition.Station{Name: "build", Prompt: "Build it."}, definition.KindAgent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the station
			// When asking its kind
			got := tt.station.Kind()

			// Then it is the expected kind
			if got != tt.want {
				t.Errorf("Kind() = %q, want %q", got, tt.want)
			}
		})
	}
}
