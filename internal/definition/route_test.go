package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRouteOrder_StartsThenFollowsNextAndSpawnsBreadthFirstAndEndsWithTheUnreached(t *testing.T) {
	// Given a factory, out of order, where plan and design start, plan goes to build, build spawns test and lint and
	// goes on to review, review's outcomes lead to merge (approved) and build (changes), and notes is reached by none
	factory := definition.Factory{Key: "gizmo", Stations: []definition.Station{
		{Name: "review", Next: definition.Next{Outcomes: map[string]string{"changes": "build", "approved": "merge"}}},
		{Name: "notes", Next: definition.Next{Station: "end"}},
		{Name: "merge", Next: definition.Next{Station: "end"}},
		{Name: "lint", Next: definition.Next{Station: "end"}},
		{Name: "build", Next: definition.Next{Station: "review"}, Spawns: []string{"test", "lint"}},
		{Name: "test", Next: definition.Next{Station: "end"}},
		{Name: "plan", StartsOn: definition.StartsOn{Label: "ready"}, Next: definition.Next{Station: "build"}},
		{Name: "design", StartsOn: definition.StartsOn{Manual: true}, Next: definition.Next{Station: "end"}},
	}}

	// When ordering its stations by route
	got := factory.RouteOrder()

	// Then the starting stations come first by name, then each next target and spawn in turn, notes last
	want := []string{"design", "plan", "build", "review", "test", "lint", "merge", "notes"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("route order (-want +got):\n%s", diff)
	}
}

func TestRouteOrder_PutsTheUnreachedStationsInNameOrder(t *testing.T) {
	// Given a factory whose only starting station leads to none, and two stations reached by none
	factory := definition.Factory{Key: "gizmo", Stations: []definition.Station{
		{Name: "zulu"},
		{Name: "start", StartsOn: definition.StartsOn{Schedule: "0 9 * * *"}, Next: definition.Next{Station: "end"}},
		{Name: "alpha"},
	}}

	// When ordering its stations by route
	got := factory.RouteOrder()

	// Then the starting station comes first and the others follow by name
	want := []string{"start", "alpha", "zulu"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("route order (-want +got):\n%s", diff)
	}
}
