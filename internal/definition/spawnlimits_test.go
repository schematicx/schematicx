package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

// spawnLimitsOf is the depth, waiting and total limits of the one factory read from dir, whose factory.yaml ends with
// extra.
func spawnLimitsOf(t *testing.T, extra string) []factory.SpawnLimit {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n"+extra)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	f := def.Factories[0]
	return []factory.SpawnLimit{f.SpawnDepth(), f.SpawnWaiting(), f.SpawnTotal()}
}

func TestRead_TakesAFactorysOwnSpawnLimits(t *testing.T) {
	// Given a factory.yaml with spawn_limits depth 1, waiting 2 and total 3
	extra := "spawn_limits: { depth: 1, waiting: 2, total: 3 }\n"

	// When reading the definition
	got := spawnLimitsOf(t, extra)

	// Then its factory's limits are 1, 2 and 3
	if diff := cmp.Diff([]factory.SpawnLimit{1, 2, 3}, got); diff != "" {
		t.Errorf("spawn limits (-want +got):\n%s", diff)
	}
}

func TestRead_GivesAFactoryWithoutSpawnLimitsTheDefaults(t *testing.T) {
	// Given a factory.yaml without spawn_limits
	extra := ""

	// When reading the definition
	got := spawnLimitsOf(t, extra)

	// Then its factory's limits are depth 2, waiting 4 and total 12
	if diff := cmp.Diff([]factory.SpawnLimit{2, 4, 12}, got); diff != "" {
		t.Errorf("spawn limits (-want +got):\n%s", diff)
	}
}

func TestRead_TakesNoneAsNoSpawnLimitAndLeavesTheOthersToTheirDefaults(t *testing.T) {
	// Given a factory.yaml whose spawn_limits sets only total, to none
	extra := "spawn_limits:\n  total: none\n"

	// When reading the definition
	got := spawnLimitsOf(t, extra)

	// Then its total has no limit and depth and waiting are the defaults
	want := []factory.SpawnLimit{2, 4, factory.NoSpawnLimit}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("spawn limits (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesSpawnLimitsThatAreNotAWholeNumberOfAtLeastOneOrNone(t *testing.T) {
	tests := []struct {
		name        string
		spawnLimits string
		wantKey     string
		wantMessage string
	}{
		{
			name: "zero", spawnLimits: "{ depth: 0 }", wantKey: "spawn_limits.depth",
			wantMessage: "spawn_limits.depth is 0; it must be a whole number of at least 1 or none",
		},
		{
			name: "negative", spawnLimits: "{ waiting: -1 }", wantKey: "spawn_limits.waiting",
			wantMessage: "spawn_limits.waiting is -1; it must be a whole number of at least 1 or none",
		},
		{
			name: "fraction", spawnLimits: "{ total: 1.5 }", wantKey: "spawn_limits.total",
			wantMessage: "spawn_limits.total is 1.5; it must be a whole number of at least 1 or none",
		},
		{
			name: "word other than none", spawnLimits: "{ depth: lots }", wantKey: "spawn_limits.depth",
			wantMessage: "spawn_limits.depth is lots; it must be a whole number of at least 1 or none",
		},
		{
			name: "null", spawnLimits: "{ total: null }", wantKey: "spawn_limits.total",
			wantMessage: "spawn_limits.total is empty; it must be a whole number of at least 1 or none",
		},
		{
			name: "tilde", spawnLimits: "{ total: ~ }", wantKey: "spawn_limits.total",
			wantMessage: "spawn_limits.total is empty; it must be a whole number of at least 1 or none",
		},
		{
			name: "blank", spawnLimits: "\n  depth:", wantKey: "spawn_limits.depth",
			wantMessage: "spawn_limits.depth is empty; it must be a whole number of at least 1 or none",
		},
		{
			name: "list", spawnLimits: "{ depth: [3] }", wantKey: "spawn_limits.depth",
			wantMessage: "spawn_limits.depth is a list; it must be a whole number of at least 1 or none",
		},
		{
			name: "map", spawnLimits: "{ waiting: { n: 3 } }", wantKey: "spawn_limits.waiting",
			wantMessage: "spawn_limits.waiting is a map; it must be a whole number of at least 1 or none",
		},
		{
			name: "null block", spawnLimits: "null", wantKey: "spawn_limits",
			wantMessage: "spawn_limits is empty; it must be a map of depth, waiting and total",
		},
		{
			name: "blank block", spawnLimits: "", wantKey: "spawn_limits",
			wantMessage: "spawn_limits is empty; it must be a map of depth, waiting and total",
		},
		{
			name: "unknown sub-key", spawnLimits: "{ width: 3 }", wantKey: "spawn_limits.width",
			wantMessage: "unknown key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a factory.yaml whose spawn_limits is the case's
			dir := t.TempDir()
			writeFile(t, dir, "factories/minimal/factory.yaml",
				"name: Minimal\nletter: M\ncolor: red\nspawn_limits: "+tt.spawnLimits+"\n")
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")

			// When reading the definition
			_, err := definition.Read(dir)

			// Then it is refused on factory.yaml naming the key and the value
			assertProblemMessage(t, err, "factories/minimal/factory.yaml", tt.wantKey, tt.wantMessage)
		})
	}
}
