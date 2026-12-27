package factory_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestEdges_DrawTheLinesBetweenStations(t *testing.T) {
	tests := []struct {
		name     string
		stations []factory.Station
		want     []factory.Edge
	}{
		{
			name: "one edge per outcome carrying its name, in outcome order",
			stations: []factory.Station{
				{
					Name: "review", StartsOn: factory.StartsOn{Label: "ready"},
					Next: factory.Next{Outcomes: map[string]string{"pass": "merge", "changes": "build"}},
				},
				{Name: "build", Next: factory.Next{Station: "review"}},
				{Name: "merge", Next: factory.Next{Station: "end"}},
			},
			want: []factory.Edge{
				{From: "review", To: "build", Outcome: "changes", Kind: factory.EdgeNext},
				{From: "review", To: "merge", Outcome: "pass", Kind: factory.EdgeNext},
				{From: "build", To: "review", Kind: factory.EdgeNext},
				{From: "merge", To: "end", Kind: factory.EdgeNext},
			},
		},
		{
			name: "two outcomes sharing a target are both kept",
			stations: []factory.Station{
				{
					Name: "check", StartsOn: factory.StartsOn{Label: "ready"},
					Next: factory.Next{Outcomes: map[string]string{"ok": "end", "skipped": "end"}},
				},
			},
			want: []factory.Edge{
				{From: "check", To: "end", Outcome: "ok", Kind: factory.EdgeNext},
				{From: "check", To: "end", Outcome: "skipped", Kind: factory.EdgeNext},
			},
		},
		{
			name: "a single exit has no outcome",
			stations: []factory.Station{
				{Name: "triage", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "build"}},
				{Name: "build", Next: factory.Next{Station: "end"}},
			},
			want: []factory.Edge{
				{From: "triage", To: "build", Kind: factory.EdgeNext},
				{From: "build", To: "end", Kind: factory.EdgeNext},
			},
		},
		{
			name: "a scheduled station keeps its edge",
			stations: []factory.Station{
				{
					Name: "sweep", StartsOn: factory.StartsOn{Schedule: "every day at 07:00"},
					Next: factory.Next{Station: "end"},
				},
			},
			want: []factory.Edge{{From: "sweep", To: "end", Kind: factory.EdgeNext}},
		},
		{
			name: "spawns give one spawn edge each and a spawn-only station's next is left out",
			stations: []factory.Station{
				{
					Name: "build", StartsOn: factory.StartsOn{Label: "ready"}, Spawns: []string{"implement", "test"},
					Next: factory.Next{Station: "end"},
				},
				{Name: "implement", Next: factory.Next{Station: "end"}},
				{Name: "test", Next: factory.Next{Outcomes: map[string]string{"pass": "end"}}},
			},
			want: []factory.Edge{
				{From: "build", To: "end", Kind: factory.EdgeNext},
				{From: "build", To: "implement", Kind: factory.EdgeSpawn},
				{From: "build", To: "test", Kind: factory.EdgeSpawn},
			},
		},
		{
			name: "a spawned station that a next also leads to keeps its next",
			stations: []factory.Station{
				{
					Name: "build", StartsOn: factory.StartsOn{Label: "ready"}, Spawns: []string{"fix"},
					Next: factory.Next{Station: "fix"},
				},
				{Name: "fix", Next: factory.Next{Station: "end"}},
			},
			want: []factory.Edge{
				{From: "build", To: "fix", Kind: factory.EdgeNext},
				{From: "build", To: "fix", Kind: factory.EdgeSpawn},
				{From: "fix", To: "end", Kind: factory.EdgeNext},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a factory with the stations
			f := factory.Factory{Key: "gizmo", Stations: tt.stations}

			// When drawing its edges
			got := f.Edges()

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
		station factory.Station
		want    string
	}{
		{"waits without a prompt", factory.Station{Name: "ci", WaitsFor: "checks"}, factory.KindWait},
		{"waits with a prompt", factory.Station{Name: "fix", WaitsFor: "checks", Prompt: "Fix it."}, factory.KindAgent},
		{"has a prompt", factory.Station{Name: "build", Prompt: "Build it."}, factory.KindAgent},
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
