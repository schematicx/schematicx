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

func TestNeedsRepo_IsTrueForAStationThatWritesOrWorksOnAPullRequest(t *testing.T) {
	tests := []struct {
		name    string
		station factory.Station
		want    bool
	}{
		{name: "lists Edit", station: factory.Station{Tools: []factory.Tool{{Name: "Read"}, {Name: "Edit"}}}, want: true},
		{name: "lists Write", station: factory.Station{Tools: []factory.Tool{{Name: "Write"}}}, want: true},
		{name: "lists Bash", station: factory.Station{Tools: []factory.Tool{{Name: "Bash"}}}, want: true},
		{name: "lists open_pr", station: factory.Station{Tools: []factory.Tool{{Name: "open_pr"}}}, want: true},
		{name: "lists push_branch", station: factory.Station{Tools: []factory.Tool{{Name: "push_branch"}}}, want: true},
		{name: "lists read_pr", station: factory.Station{Tools: []factory.Tool{{Name: "read_pr"}}}, want: true},
		{name: "lists review_pr", station: factory.Station{Tools: []factory.Tool{{Name: "review_pr"}}}, want: true},
		{name: "lists comment_pr", station: factory.Station{Tools: []factory.Tool{{Name: "comment_pr"}}}, want: true},
		{name: "lists answer_thread", station: factory.Station{Tools: []factory.Tool{{Name: "answer_thread"}}}, want: true},
		{name: "lists merge_pr", station: factory.Station{Tools: []factory.Tool{{Name: "merge_pr"}}}, want: true},
		{name: "waits for its PR to merge", station: factory.Station{WaitsFor: factory.WaitPRMerged}, want: true},
		{name: "waits for a person's approval", station: factory.Station{WaitsFor: factory.WaitPersonApproval}, want: true},
		{name: "waits for a person's reply", station: factory.Station{WaitsFor: factory.WaitPersonReply}, want: true},
		{
			name:    "plans with read-only tools and set_repo",
			station: factory.Station{Tools: []factory.Tool{{Name: "Read"}, {Name: "Grep"}, {Name: "set_repo"}}},
			want:    false,
		},
		{name: "lists merge_subissue", station: factory.Station{Tools: []factory.Tool{{Name: "merge_subissue"}}}, want: true},
		{
			name: "leaves only once checks pass",
			station: factory.Station{Next: factory.Next{
				Station: "end", Requires: map[string]*factory.Requires{"": {ChecksPassed: true}},
			}},
			want: true,
		},
		{
			name: "leaves only once a person approves",
			station: factory.Station{Next: factory.Next{
				Outcomes: map[string]string{"pass": "end"},
				Requires: map[string]*factory.Requires{"pass": {Approved: []string{factory.PersonApprover}}},
			}},
			want: true,
		},
		{
			name: "leaves once threads are answered or by another exit that requires nothing",
			station: factory.Station{Next: factory.Next{
				Outcomes: map[string]string{"pass": "end", "stuck": "end"},
				Requires: map[string]*factory.Requires{"pass": {ThreadsAnswered: true}},
			}},
			want: false,
		},
		{
			name: "leaves once other stations passed",
			station: factory.Station{Next: factory.Next{
				Station: "end", Requires: map[string]*factory.Requires{"": {Passed: []string{"review"}}},
			}},
			want: false,
		},
		{name: "lists no tools", station: factory.Station{}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the station

			// When asking whether a work item needs a repo there
			got := tt.station.NeedsRepo()

			// Then the answer follows its tools, its wait and its exits' requires
			if got != tt.want {
				t.Errorf("NeedsRepo() = %v, want %v", got, tt.want)
			}
		})
	}
}
