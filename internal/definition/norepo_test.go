package definition_test

import (
	"fmt"
	"strings"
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

func TestRead_RefusesAHandStartedStationThatListsSetRepoAndBash(t *testing.T) {
	// Given a factory whose hand-started plan lists set_repo and Bash, which writes in a working copy
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/plan.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Bash, set_repo]\nnext: end\n---\nP.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on plan's starts_on, as plan itself needs a repo
	assertProblemMessage(t, err, "factories/minimal/stations/plan.md", "starts_on.manual",
		"reaches plan, which needs one, by plan before any station listing set_repo")
}

func TestRead_RefusesAFactoryWhereAWorkItemStartedByHandSpawnsAtABuildingStationBeforeSetRepo(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, spawns at implement, which lists Edit
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [implement]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\ntools: [Read, Edit]\nnext: end\n---\nI.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on triage's starts_on naming the spawn at implement
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches implement, which needs one, by triage spawning implement before any station listing set_repo")
}

func TestRead_RefusesAFactoryWhereAWorkItemStartedByHandReachesAStationWhoseOnlyExitNeedsChecksBeforeSetRepo(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, leads to verify, listing Read, whose only exit
	// requires passed checks, which are read on a pull request
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nnext: verify\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/verify.md", "---\ntools: [Read]\n"+
		"next: { to: end, requires: { checks_passed: true } }\n---\nV.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on triage's starts_on naming the way to verify
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches verify, which needs one, by triage → verify before any station listing set_repo")
}

func TestRead_RefusesAFactoryWhereAWorkItemStartedByHandSpawnsTwoLevelsDownAtABuildingStationBeforeSetRepo(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, spawns at research, listing Read, which spawns at
	// implement, which lists Edit
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [research]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/research.md", "---\ntools: [Read]\n"+
		"spawns: [implement]\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\ntools: [Read, Edit]\nnext: end\n---\nI.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on triage's starts_on naming the spawns down to implement
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches implement, which needs one, by triage spawning research spawning implement before any station "+
			"listing set_repo")
}

func TestRead_AcceptsAFactoryWhereASpawnedStationWithSetRepoSpawnsAtABuildingStation(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, spawns at research, listing Read and set_repo, which
	// spawns at implement, which lists Edit
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [research]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/research.md", "---\ntools: [Read, set_repo]\n"+
		"spawns: [implement]\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\ntools: [Read, Edit]\nnext: end\n---\nI.\n")

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it is accepted, as research's agent can set the repo before it spawns
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}

func TestRead_AcceptsASetRepoStationWhoseSkipLeadsToABuildingStation(t *testing.T) {
	// Given a factory whose hand-started plan, listing Read and set_repo, leads to build, which lists Edit, and to
	// review, which reviews the pull request and sends changes back to plan, and plan is skipped to build once review
	// has passed
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/plan.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read, set_repo]\nskip: { when: { passed: [review] }, to: build }\nnext: build\n---\nP.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\ntools: [Read, Edit]\nnext: review\n---\nB.\n")
	writeFile(t, dir, "factories/minimal/stations/review.md", "---\ntools: [Read, read_pr]\n"+
		"next: { pass: end, changes: plan }\n---\nR.\n")

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it is accepted, as plan's skip can only hold once review has run, which needs the repo plan sets
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}

func TestRead_AcceptsAFactoryWhereAStationBeforeSetRepoIsSkippedToABuildingStationOnPassedChecks(t *testing.T) {
	// Given a factory whose hand-started triage, listing Read, leads to plan, which lists set_repo, then build, which
	// lists Edit, and triage is skipped to build once the pull request's checks pass
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nskip: { when: { checks_passed: true }, to: build }\nnext: plan\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/plan.md", "---\ntools: [Read, set_repo]\nnext: build\n---\nP.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\ntools: [Read, Edit]\nnext: end\n---\nB.\n")

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it is accepted, as triage's skip can only hold once the work item has a pull request, which needs a repo
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}

func TestRead_RefusesASpawnThreeLevelsDownAtABuildingStationWhenTheFactorysDepthIsThree(t *testing.T) {
	// Given a factory with spawn depth 3 whose hand-started triage, listing Read, spawns at research, which spawns at
	// design, which spawns at implement, which lists Edit
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\nspawn_limits: { depth: 3 }\n")
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [research]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/research.md", "---\ntools: [Read]\nspawns: [design]\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/design.md", "---\ntools: [Read]\nspawns: [implement]\nnext: end\n---\nD.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\ntools: [Read, Edit]\nnext: end\n---\nI.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused on triage's starts_on naming the spawns down to implement
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches implement, which needs one, by triage spawning research spawning design spawning implement before "+
			"any station listing set_repo")
}

func TestRead_EndsTheSpawnWalkOnACycleWhenTheFactoryHasNoDepthLimit(t *testing.T) {
	// Given a factory with no spawn depth limit whose hand-started triage, listing Read, spawns at research, which
	// spawns at design, which spawns at research again, and no station needs a repo
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml",
		"name: Minimal\nletter: M\ncolor: red\nspawn_limits: { depth: none }\n")
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [research]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/research.md", "---\ntools: [Read]\nspawns: [design]\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/design.md", "---\ntools: [Read]\nspawns: [research]\nnext: end\n---\nD.\n")

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it ends and is accepted
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}

func TestRead_EndsTheSpawnWalkOnADenseGraphOfSpawnsWhenTheFactoryHasNoDepthLimit(t *testing.T) {
	// Given a factory with no spawn depth limit whose hand-started s0 and twelve more stations, all listing Read,
	// each spawn at every other one, and no station needs a repo
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml",
		"name: Minimal\nletter: M\ncolor: red\nspawn_limits: { depth: none }\n")
	const count = 13
	for i := range count {
		var others []string
		for j := range count {
			if j != i {
				others = append(others, fmt.Sprintf("s%d", j))
			}
		}
		start := ""
		if i == 0 {
			start = "starts_on: { manual: true }\n"
		}
		writeFile(t, dir, fmt.Sprintf("factories/minimal/stations/s%d.md", i), "---\n"+start+
			"tools: [Read]\nspawns: ["+strings.Join(others, ", ")+"]\nnext: end\n---\nS.\n")
	}

	// When reading the definition
	_, err := definition.Read(dir)
	// Then it ends and is accepted
	if err != nil {
		t.Errorf("Read: %v, want it accepted", err)
	}
}

func TestRead_RefusesASpawnAtABuildingStationByTheShortestWayToTheStationThatSpawnsIt(t *testing.T) {
	// Given a factory with spawn depth 2 whose hand-started triage, listing Read, spawns at research and at design,
	// research spawns at design too, and design spawns at implement, which lists Edit
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
	writeFile(t, dir, "factories/minimal/stations/triage.md", "---\nstarts_on: { manual: true }\n"+
		"tools: [Read]\nspawns: [research, design]\nnext: end\n---\nT.\n")
	writeFile(t, dir, "factories/minimal/stations/research.md", "---\ntools: [Read]\nspawns: [design]\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/design.md", "---\ntools: [Read]\nspawns: [implement]\nnext: end\n---\nD.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\ntools: [Read, Edit]\nnext: end\n---\nI.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused naming implement reached two levels down, through design spawned by triage
	assertProblemMessage(t, err, "factories/minimal/stations/triage.md", "starts_on.manual",
		"reaches implement, which needs one, by triage spawning design spawning implement before any station "+
			"listing set_repo")
}
