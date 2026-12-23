package definition_test

import (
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
		{"unknown key in an exit", "next: { merged: { to: end, when: x } }", "next.merged.when"},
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

func TestCheckIdentities_RefusesAnApprovedNameThatIsNeitherAnIdentityNorPerson(t *testing.T) {
	// Given a station whose done exit requires approval from altair, person and vega, with only altair configured
	station, err := readStation(t, "next: { done: { to: end, requires: { approved: [altair, person, vega] } } }")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	def := definition.Definition{Factories: []definition.Factory{{Key: "minimal", Stations: []definition.Station{station}}}}

	// When checking its identities against altair
	problems := definition.CheckIdentities(def, []string{"altair"})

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
