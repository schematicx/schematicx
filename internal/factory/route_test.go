package factory_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
)

func TestRouteOrder_StartsThenFollowsNextAndSpawnsBreadthFirstAndEndsWithTheUnreached(t *testing.T) {
	// Given a factory, out of order, where plan and design start, plan goes to build, build spawns test and lint and
	// goes on to review, review's outcomes lead to merge (approved) and build (changes), and notes is reached by none
	f := factory.Factory{Key: "gizmo", Stations: []factory.Station{
		{Name: "review", Next: factory.Next{Outcomes: map[string]string{"changes": "build", "approved": "merge"}}},
		{Name: "notes", Next: factory.Next{Station: "end"}},
		{Name: "merge", Next: factory.Next{Station: "end"}},
		{Name: "lint", Next: factory.Next{Station: "end"}},
		{Name: "build", Next: factory.Next{Station: "review"}, Spawns: []string{"test", "lint"}},
		{Name: "test", Next: factory.Next{Station: "end"}},
		{Name: "plan", StartsOn: factory.StartsOn{Label: "ready"}, Next: factory.Next{Station: "build"}},
		{Name: "design", StartsOn: factory.StartsOn{Manual: true}, Next: factory.Next{Station: "end"}},
	}}

	// When ordering its stations by route
	got := f.RouteOrder()

	// Then the starting stations come first by name, then each next target and spawn in turn, notes last
	want := []string{"design", "plan", "build", "review", "test", "lint", "merge", "notes"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("route order (-want +got):\n%s", diff)
	}
}

func TestRouteOrder_PutsTheUnreachedStationsInNameOrder(t *testing.T) {
	// Given a factory whose only starting station leads to none, and two stations reached by none
	f := factory.Factory{Key: "gizmo", Stations: []factory.Station{
		{Name: "zulu"},
		{Name: "start", StartsOn: factory.StartsOn{Schedule: "0 9 * * *"}, Next: factory.Next{Station: "end"}},
		{Name: "alpha"},
	}}

	// When ordering its stations by route
	got := f.RouteOrder()

	// Then the starting station comes first and the others follow by name
	want := []string{"start", "alpha", "zulu"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("route order (-want +got):\n%s", diff)
	}
}
