package definition_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
)

// readStation reads a factory with build, merge, the review station review and the station answer written with front, and returns answer.
func readStation(t *testing.T, front string) (definition.Station, error) {
	t.Helper()
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\n"+front+"\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\nnext: end\n---\nB.\n")
	writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nnext: end\n---\nM.\n")
	writeFile(t, dir, "factories/minimal/stations/review.md", "---\ntools: [read_pr]\nnext: end\n---\nR.\n")
	def, err := definition.Read(dir)
	for _, s := range def.Factories[0].Stations {
		if s.Name == "answer" {
			return s, err
		}
	}
	t.Fatalf("no station answer in %+v", def)
	return definition.Station{}, err
}

func TestRead_ReadsExitsWrittenAsNamesAndAsMapsWithRequires(t *testing.T) {
	tests := []struct {
		name  string
		front string
		want  definition.Next
	}{
		{
			name:  "outcome exits with and without requires",
			front: "next: { done: { to: end, requires: { approved: [altair, polaris] } }, other: build }",
			want: definition.Next{
				Outcomes: map[string]string{"done": "end", "other": "build"},
				Requires: map[string]*definition.Requires{"done": {Approved: []string{"altair", "polaris"}}},
			},
		},
		{
			name:  "single exit with requires",
			front: "next: { to: merge, requires: { approved: [altair] } }",
			want: definition.Next{
				Station:  "merge",
				Requires: map[string]*definition.Requires{"": {Approved: []string{"altair"}}},
			},
		},
		{
			name:  "an empty requires",
			front: "next: { to: merge, requires: {} }",
			want:  definition.Next{Station: "merge", Requires: map[string]*definition.Requires{"": {}}},
		},
		{
			name:  "a map exit without requires",
			front: "next: { pass: { to: merge } }",
			want:  definition.Next{Outcomes: map[string]string{"pass": "merge"}},
		},
		{
			name:  "an outcome a merge key brings in that the map sets itself",
			front: "next: { <<: { pass: null, other: { to: build, when: x } }, pass: end, other: build }",
			want:  definition.Next{Outcomes: map[string]string{"pass": "end", "other": "build"}},
		},
		{
			name:  "a single exit whose requires a merge key brings in",
			front: "next: { <<: { requires: { approved: [altair] } }, to: merge }",
			want: definition.Next{
				Station:  "merge",
				Requires: map[string]*definition.Requires{"": {Approved: []string{"altair"}}},
			},
		},
		{
			name:  "a single exit only a merge key brings in",
			front: "next: { <<: { to: merge, requires: { checks_passed: true } } }",
			want: definition.Next{
				Station:  "merge",
				Requires: map[string]*definition.Requires{"": {ChecksPassed: true}},
			},
		},
		{
			name:  "a single exit's to that wins over the one a merge key brings in",
			front: "next: { <<: { to: build }, to: merge }",
			want:  definition.Next{Station: "merge"},
		},
		{
			name:  "a single exit whose merged map repeats requires through an alias, where the first wins",
			front: "next: { to: end, <<: { &r requires: {}, *r : { typo: true } } }",
			want:  definition.Next{Station: "end", Requires: map[string]*definition.Requires{"": {}}},
		},
		{
			name: "every key of requires",
			front: "next: { to: merge, requires: { approved: [person], passed: [review], threads_answered: true, " +
				"checks_passed: true } }",
			want: definition.Next{Station: "merge", Requires: map[string]*definition.Requires{"": {
				Approved: []string{"person"}, Passed: []string{"review"}, ThreadsAnswered: true, ChecksPassed: true,
			}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose next is the case's
			front := tt.front

			// When reading the definition
			got, err := readStation(t, front)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}

			// Then next holds each exit's station and conditions
			if diff := cmp.Diff(tt.want, got.Next); diff != "" {
				t.Errorf("next (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_RefusesAnExitMapNamingItsFaultyKey(t *testing.T) {
	tests := []struct {
		name    string
		front   string
		wantKey string
	}{
		{
			"unknown key under an outcome's requires", "next: { merged: { to: end, requires: { foo: 1 } } }",
			"next.merged.requires.foo",
		},
		{"unknown key under a single exit's requires", "next: { to: end, requires: { foo: 1 } }", "next.requires.foo"},
		{
			"unknown key under requires written as an alias of another name",
			"next: { to: &checks_passed end, requires: { *checks_passed : true } }",
			"next.requires.end",
		},
		{
			"a condition key with a binary tag", "next: { to: end, requires: { !!binary approved: [unknown] } }",
			"next.requires.approved",
		},
		{"an outcome with a binary tag", "next: { !!binary bWVyZ2Vk: end }", "next.bWVyZ2Vk"},
		{
			"an outcome tagged as a merge key", "next: { !!merge merged: { to: end, requires: { to: end } } }",
			"next.merged",
		},
		{
			"unknown key under an exit a merge key brings in",
			"next: { <<: { merged: { to: end, requires: { checks_passed_typo: true } } } }",
			"next.merged.requires.checks_passed_typo",
		},
		{"unknown key in an exit", "next: { merged: { to: end, when: x } }", "next.merged.when"},
		{
			"unknown key in an outcome repeated through an alias",
			"next: { &p pass: end, *p : { to: end, requires: { typo: true } } }", "next.pass.requires.typo",
		},
		{"unknown key a merge key brings into a single exit", "next: { <<: { to: end, requires: {}, when: x } }", "next.when"},
		{
			"unknown key a merge key brings into a single exit's requires",
			"next: { to: end, requires: { <<: { foo: 1 } } }", "next.requires.foo",
		},
		{"an outcome exit without to", "next: { merged: { requires: { approved: [altair] } } }", "next.merged.to"},
		{"a single exit without to", "next: { requires: { approved: [altair] } }", "next.to"},
		{"to naming no station", "next: { merged: { to: nowhere } }", "next.merged"},
		{"single to naming no station", "next: { to: nowhere, requires: {} }", "next"},
		{"passed naming no station", "next: { to: merge, requires: { passed: [nosuch] } }", "next.requires.passed"},
		{
			"passed naming a station that is not a review station",
			"next: { done: { to: merge, requires: { passed: [build] } } }", "next.done.requires.passed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose next has the case's fault
			front := tt.front

			// When reading the definition
			_, err := readStation(t, front)

			// Then it is refused naming the station's file and the key
			assertProblem(t, err, "factories/minimal/stations/answer.md", tt.wantKey)
		})
	}
}

func TestRead_RefusesAPersonReplyWaitStationWhoseExitRequiresAnsweredThreads(t *testing.T) {
	// Given a wait station for a person's reply whose exit requires answered threads
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: build\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md",
		"---\nwaits_for: person_reply\nnext: { to: end, requires: { threads_answered: true } }\n---\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused at next.requires.threads_answered of build.md
	assertProblem(t, err, "factories/minimal/stations/build.md", "next.requires.threads_answered")
}

func TestCheckIdentities_RefusesAnApprovedNameThatIsNeitherAnIdentityNorAnOutsideReviewerNorPerson(t *testing.T) {
	// Given a station whose done exit requires approval from altair, coderabbit, person and vega, with only altair
	// configured as an identity and coderabbit as an outside reviewer
	station, err := readStation(t,
		"next: { done: { to: end, requires: { approved: [altair, coderabbit, person, vega] } } }")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	def := definition.Definition{Factories: []definition.Factory{{Key: "minimal", Stations: []definition.Station{station}}}}

	// When checking its identities against altair and coderabbit
	problems := definition.CheckIdentities(def, []string{"altair"}, []string{"coderabbit"})

	// Then only vega is refused, under the exit's approved key in the station's file
	if len(problems) != 1 {
		t.Fatalf("problems = %v, want one", problems)
	}
	p := problems[0]
	if p.File != "factories/minimal/stations/answer.md" || p.Key != "next.done.requires.approved" ||
		!strings.Contains(p.Message, "vega") {
		t.Errorf("problem = %+v, want vega under next.done.requires.approved of answer.md", p)
	}
}

func TestCheckIdentities_RefusesAPostsAsNamingAnOutsideReviewer(t *testing.T) {
	// Given a station that posts as coderabbit, which config.yaml names as an outside reviewer
	station, err := readStation(t, "posts_as: coderabbit\nnext: end")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	def := definition.Definition{Factories: []definition.Factory{{Key: "minimal", Stations: []definition.Station{station}}}}

	// When checking its identities against no identity and the outside reviewer coderabbit
	problems := definition.CheckIdentities(def, nil, []string{"coderabbit"})

	// Then its posts_as is refused, as the factory holds no token to post as an outside reviewer
	if len(problems) != 1 || problems[0].Key != "posts_as" || !strings.Contains(problems[0].Message, "coderabbit") {
		t.Errorf("problems = %v, want one under posts_as naming coderabbit", problems)
	}
}

func TestRead_RefusesAMergeStationsSingleExitToEndWithoutRequiresNamingItsReviewStation(t *testing.T) {
	// Given a factory whose review station is check and whose merge station's single exit to end has no requires
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nstarts_on: { label: ready }\ntools: [merge_pr]\nnext: end\n---\nM.\n")
	writeFile(t, dir, "factories/minimal/stations/check.md", "---\ntools: [read_pr]\nnext: merge\n---\nC.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it refuses next of merge.md with the conditions, passed naming check
	want := definition.ProblemErrors{{
		File: "factories/minimal/stations/merge.md", Key: "next",
		Message: "the exit to end of a merge station needs requires, the conditions that must hold before it merges " +
			"(requires: {} for none). The conditions closest to the built-in rules, ready to paste:\n" +
			"next:\n  to: end\n  requires:\n    passed: [check]\n    threads_answered: true\n    checks_passed: true",
	}}
	if diff := cmp.Diff(want, err); diff != "" {
		t.Errorf("Read error (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAMergeStationsExitWithoutRequiresLeavingOutPassedWithoutAReviewStation(t *testing.T) {
	// Given a factory with no review station whose merge station's single exit to end has no requires
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nstarts_on: { label: ready }\ntools: [merge_pr]\nnext: end\n---\nM.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it refuses next of merge.md with the two other conditions, saying why passed is left out
	want := definition.ProblemErrors{{
		File: "factories/minimal/stations/merge.md", Key: "next",
		Message: "the exit to end of a merge station needs requires, the conditions that must hold before it merges " +
			"(requires: {} for none). The factory has no review station, so passed is left out: add one and name it " +
			"in passed: [<station>]. The conditions closest to the built-in rules, ready to paste:\n" +
			"next:\n  to: end\n  requires:\n    threads_answered: true\n    checks_passed: true",
	}}
	if diff := cmp.Diff(want, err); diff != "" {
		t.Errorf("Read error (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAMergeStationsExitWithoutRequiresNotNamingAMergingStationInPassed(t *testing.T) {
	// Given a factory whose only station that reads the PR is its merge station, whose exit to end has no requires
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md",
		"---\nstarts_on: { label: ready }\ntools: [read_pr, merge_pr]\nnext: end\n---\nM.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the printed conditions leave passed out, as a merging station's runs never count as reviews
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) || len(problems) != 1 ||
		!strings.Contains(problems[0].Message, "The factory has no review station") ||
		strings.Contains(problems[0].Message, "passed: [merge]") {
		t.Errorf("Read error = %v, want one problem leaving passed out", err)
	}
}

func TestRead_RefusesEveryMergeStationsExitToEndWithoutRequires(t *testing.T) {
	// Given a factory with two merge stations, the first one's exit to end requiring nothing and the second one's
	// leaving out requires
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md",
		"---\nstarts_on: { label: ready }\ntools: [merge_pr]\nnext: { to: end, requires: {} }\n---\nM.\n")
	writeFile(t, dir, "factories/minimal/stations/merge2.md", "---\ntools: [merge_pr]\nnext: end\n---\nM.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it refuses next of merge2.md
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) || len(problems) != 1 || problems[0].File != "factories/minimal/stations/merge2.md" ||
		problems[0].Key != "next" {
		t.Errorf("Read error = %v, want one problem at next of merge2.md", err)
	}
}

func TestRead_RefusesAMergeStationsSingleExitToAnotherStationWithoutRequires(t *testing.T) {
	// Given a merge station whose only exit leads to verify, which leads to end, with requires left out
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md",
		"---\nstarts_on: { label: ready }\ntools: [merge_pr]\nnext: verify\n---\nM.\n")
	writeFile(t, dir, "factories/minimal/stations/verify.md", "---\nnext: end\n---\nV.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it refuses next of merge.md
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) || len(problems) != 1 || problems[0].File != "factories/minimal/stations/merge.md" ||
		problems[0].Key != "next" {
		t.Errorf("Read error = %v, want one problem at next of merge.md", err)
	}
}

func TestRead_RefusesAMergeStationWithTwoExitsToEnd(t *testing.T) {
	// Given a merge station whose outcomes merged and skipped both lead to end, each with requires: {}
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nstarts_on: { label: ready }\ntools: [merge_pr]\n"+
		"next: { merged: { to: end, requires: {} }, skipped: { to: end, requires: {} } }\n---\nM.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it refuses next of merge.md, naming both outcomes
	want := definition.ProblemErrors{{
		File: "factories/minimal/stations/merge.md", Key: "next",
		Message: "a merge station has one exit to end, as merge_pr checks its conditions before the outcome is " +
			"named; merged, skipped all lead to end",
	}}
	if diff := cmp.Diff(want, err); diff != "" {
		t.Errorf("Read error (-want +got):\n%s", diff)
	}
}

func TestRead_ReadsRequiresOnAWaitStationsExit(t *testing.T) {
	// Given a wait station for a person's approval whose exit to end requires a person's approval
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nB.\n")
	writeFile(t, dir, "factories/minimal/stations/approve.md",
		"---\nwaits_for: person_approval\nnext: { to: end, requires: { approved: [person] } }\n---\n")

	// When reading the definition
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// Then approve's exit leads to end and requires a person's approval
	approve := def.Factories[0].Stations[0]
	if approve.Name != "approve" {
		approve = def.Factories[0].Stations[1]
	}
	want := &definition.Requires{Approved: []string{"person"}}
	if diff := cmp.Diff(want, approve.Next.ExitRequires("")); approve.Next.Station != "end" || diff != "" {
		t.Errorf("approve next = %q, requires (-want +got):\n%s", approve.Next.Station, diff)
	}
}

func TestRead_RefusesNextThatMergesItself(t *testing.T) {
	// Given a station whose next merges itself through an alias
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/build.md",
		"---\nstarts_on: { label: ready }\nnext: &exits {<<: *exits, merged: end}\n---\nB.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it is refused at next of build.md
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) || len(problems) != 1 || problems[0].File != "factories/minimal/stations/build.md" ||
		problems[0].Key != "next" {
		t.Errorf("Read error = %v, want one problem at next of build.md", err)
	}
}

func TestRead_KeepsTheOutcomeOfTheFirstMapOfAMergeSequence(t *testing.T) {
	// Given a next that merges two maps setting the same outcome, the first to end and the second to nothing
	front := "next: { <<: [{pass: end}, {pass: null}] }"

	// When reading the definition
	got, err := readStation(t, front)
	// Then it reads, with the outcome leading where the first map sends it
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if diff := cmp.Diff(map[string]string{"pass": "end"}, got.Next.Outcomes); diff != "" {
		t.Errorf("outcomes (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAMergeSequenceWhoseFirstMapLeavesAnOutcomeEmpty(t *testing.T) {
	// Given a next that merges two maps setting the same outcome, the first to nothing and the second to end
	front := "next: { <<: [{pass: null}, {pass: end}] }"

	// When reading the definition
	_, err := readStation(t, front)

	// Then it is refused at next.pass
	assertProblem(t, err, "factories/minimal/stations/answer.md", "next.pass")
}

func TestRead_RefusesOutcomesBesideToSayingToAndRequiresAreNoOutcomeNames(t *testing.T) {
	tests := []struct{ name, front string }{
		{"an outcome named to beside another", "next: { to: end, other: build }"},
		{"an outcome named requires", "next: { requires: end }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a next map that uses to or requires as an outcome name
			front := tt.front

			// When reading the definition
			_, err := readStation(t, front)

			// Then a problem at next says that to and requires make next one exit
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) || !slices.ContainsFunc(problems, func(p definition.Problem) bool {
				return p.Key == "next" && strings.Contains(p.Message, "to and requires are no outcome names")
			}) {
				t.Errorf("Read error = %v, want a problem at next saying to and requires are no outcome names", err)
			}
		})
	}
}

// readPassingMerge reads a factory whose station answer requires that its merge station merge passed, with build
// written as buildFront and merge's next as mergeNext, and returns the error.
func readPassingMerge(t *testing.T, buildFront, mergeNext string) error {
	t.Helper()
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready }\nnext: { to: build, requires: { passed: [merge] } }\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\n"+buildFront+"\n---\nB.\n")
	writeFile(t, dir, "factories/minimal/stations/merge.md",
		"---\ntools: [read_pr, merge_pr]\nnext: "+mergeNext+"\n---\nM.\n")
	_, err := definition.Read(dir)
	return err
}

const mergeWithPass = "{ pass: { to: end, requires: {} }, changes: build }"

func TestRead_RefusesPassedNamingAMergeStationNoStationSpawns(t *testing.T) {
	// Given a factory where passed names a merge station with a pass outcome that no station spawns
	build := "next: end"

	// When reading the definition
	err := readPassingMerge(t, build, mergeWithPass)

	// Then it is refused at next.requires.passed of answer.md
	assertProblem(t, err, "factories/minimal/stations/answer.md", "next.requires.passed")
}

func TestRead_RefusesPassedNamingASpawnedMergeStationWithoutAPassOutcome(t *testing.T) {
	// Given a factory where passed names a merge station that build spawns, whose single exit is no pass outcome
	mergeNext := "{ to: end, requires: {} }"

	// When reading the definition
	err := readPassingMerge(t, "spawns: [merge]\nnext: end", mergeNext)

	// Then it is refused at next.requires.passed of answer.md
	assertProblem(t, err, "factories/minimal/stations/answer.md", "next.requires.passed")
}

func TestRead_ReadsPassedNamingASpawnedMergeStationWithAPassOutcome(t *testing.T) {
	// Given a factory where passed names a merge station with a pass outcome that build spawns
	build := "spawns: [merge]\nnext: end"

	// When reading the definition
	err := readPassingMerge(t, build, mergeWithPass)
	// Then it reads
	if err != nil {
		t.Errorf("Read: %v", err)
	}
}
