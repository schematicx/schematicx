package definition_test

import (
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_RefusesAFactoryWhereAWorkItemStartedByHandReachesABuildingStationBeforeSetRepo(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, leads to build, which lists Edit, and no station lists
	// set_repo
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nnext: build\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\ntools: [Read, Edit]\nnext: end\n---\nB.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on triage's starts_on naming the way to build and set_repo
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches build, which needs one, by triage → build before any station listing set_repo")
}

func TestRead_AcceptsAFactoryWhereAPlanningStationWithSetRepoComesBeforeTheBuildingStation(t *testing.T) {
	// Given a factory whose hand-started plan, listing Read and set_repo, leads to build, which lists Edit
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/plan.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read, set_repo]\nnext: build\n---\nP.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\ntools: [Read, Edit]\nnext: end\n---\nB.\n")

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it is accepted
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}
