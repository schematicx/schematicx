package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

func TestLabelNames_ListsEveryLabelOfEveryFactorySortedOnce(t *testing.T) {
	// Given two factories, both starting on ready, one also on bug, with a shared station name
	def := factory.Definition{Factories: []factory.Factory{
		{Key: "feature", Stations: []factory.Station{
			{Name: "plan", StartsOn: factory.StartsOn{Label: "ready"}},
			{Name: "build"},
		}},
		{Key: "fix", Stations: []factory.Station{
			{Name: "build", StartsOn: factory.StartsOn{Label: " bug "}},
			{Name: "triage", StartsOn: factory.StartsOn{Label: "ready"}},
			{Name: "sweep", StartsOn: factory.StartsOn{Schedule: "@daily"}},
		}},
	}}

	// When listing its labels
	got := definition.LabelNames(def)

	// Then they are every station, trigger, factory, done and sub-issue done label, sorted, each once
	want := []string{
		"bug",
		"factory:build", "factory:done", "factory:feature", "factory:fix",
		"factory:plan", "factory:subissue-done", "factory:sweep", "factory:triage",
		"ready",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("labels mismatch (-want +got):\n%s", diff)
	}
}

func TestLabelNames_ListsAFactorysOwnSubissueDoneLabelInsteadOfTheDefault(t *testing.T) {
	// Given a factory whose factory.yaml sets subissue_done_label: done-x
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\nsubissue_done_label: done-x\n")
	writeFile(t, dir, "factories/minimal/stations/a.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// When listing its labels
	got := definition.LabelNames(def)

	// Then done-x is listed and the default factory:subissue-done is not
	want := []string{"done-x", "factory:a", "factory:done", "factory:minimal"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("labels mismatch (-want +got):\n%s", diff)
	}
}
