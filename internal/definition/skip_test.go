package definition_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

func TestRead_ReadsAStationsSkipWithItsConditionsAndTarget(t *testing.T) {
	// Given a station that is skipped to review when altair approved
	front := "next: end\nskip: { when: { approved: [altair] }, to: review }"

	// When reading the definition
	got, err := readStation(t, front)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// Then the station's skip holds the condition and the target
	want := &factory.Skip{When: &factory.Requires{Approved: []string{"altair"}}, To: "review"}
	if diff := cmp.Diff(want, got.Skip); diff != "" {
		t.Errorf("skip (-want +got):\n%s", diff)
	}
}

func TestRead_ReadsSkipConditionsAMergeKeyBringsIn(t *testing.T) {
	// Given a station whose skip conditions come in through a YAML merge key
	front := "next: end\nskip: { when: { <<: { checks_passed: true } }, to: review }"

	// When reading the definition
	got, err := readStation(t, front)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// Then the skip holds the merged condition
	want := &factory.Skip{When: &factory.Requires{ChecksPassed: true}, To: "review"}
	if diff := cmp.Diff(want, got.Skip); diff != "" {
		t.Errorf("skip (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAnUnknownKeyUnderSkip(t *testing.T) {
	tests := []struct {
		name    string
		front   string
		wantKey string
	}{
		{"beside when and to", "next: end\nskip: { when: { approved: [a] }, to: build, unless: x }", "skip.unless"},
		{"under when", "next: end\nskip: { when: { approved: [a], foo: 1 }, to: build }", "skip.when.foo"},
		{"brought in by a merge key", "next: end\nskip: { when: { <<: { foo: 1 } }, to: build }", "skip.when.foo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose skip has the case's unknown key
			front := tt.front

			// When reading the definition
			_, err := readStation(t, front)

			// Then it is refused naming the station's file and the key
			assertProblem(t, err, "factories/minimal/stations/answer.md", tt.wantKey)
		})
	}
}

func TestRead_RefusesASkipTheEngineCannotFollow(t *testing.T) {
	tests := []struct {
		name        string
		skip        string
		wantKey     string
		wantMessage string
	}{
		{"without when", "{ to: build }", "skip.when", "needs when"},
		{"bare, so without when", "", "skip.when", "needs when"},
		{"bare, so without to", "", "skip.to", "needs to"},
		{"null, so without when", "null", "skip.when", "needs when"},
		{"with an empty when", "{ when: {}, to: build }", "skip.when", "needs when"},
		{"without to", "{ when: { approved: [altair] } }", "skip.to", "needs to"},
		{"to end", "{ when: { approved: [altair] }, to: end }", "skip.to", "not to end"},
		{"to no station", "{ when: { approved: [altair] }, to: nowhere }", "skip.to", "no station nowhere in factory minimal"},
		{"to itself", "{ when: { approved: [altair] }, to: answer }", "skip.to", "circle: answer → answer"},
		{"passed naming no review station", "{ when: { passed: [build] }, to: build }", "skip.when.passed", "not a review station"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose skip is the case's
			front := "next: end\nskip: " + tt.skip

			// When reading the definition
			_, err := readStation(t, front)

			// Then it is refused in the station's file under the case's key with the case's message
			assertProblemMessage(t, err, "factories/minimal/stations/answer.md", tt.wantKey, tt.wantMessage)
		})
	}
}

func TestRead_RefusesSkipsThatLeadRoundInACircle(t *testing.T) {
	// Given review-a skipping to review-b and review-b skipping to review-a
	dir := skipFactory(t, map[string]string{
		"review-a": "tools: [read_pr]\nnext: review-b\nskip: { when: { approved: [altair] }, to: review-b }",
		"review-b": "tools: [read_pr]\nnext: end\nskip: { when: { approved: [polaris] }, to: review-a }",
	})

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the circle is refused in both station files, naming it
	for _, file := range []string{"review-a", "review-b"} {
		assertProblemMessage(t, err, "factories/minimal/stations/"+file+".md", "skip.to",
			"skip leads round in a circle: review-a → review-b → review-a")
	}
}

func TestCheckIdentities_RefusesASkipApprovedNameThatIsNeitherAnIdentityNorAnOutsideReviewerNorPerson(t *testing.T) {
	// Given a station skipped when vega approved, with only altair configured as an identity
	station, err := readStation(t, "next: end\nskip: { when: { approved: [altair, vega] }, to: review }")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	def := factory.Definition{Factories: []factory.Factory{{Key: "minimal", Stations: []factory.Station{station}}}}

	// When checking its identities against altair
	problems := definition.CheckIdentities(def, []string{"altair"}, nil)

	// Then only vega is refused, under skip.when.approved
	if len(problems) != 1 || problems[0].Key != "skip.when.approved" || !strings.Contains(problems[0].Message, "vega") {
		t.Errorf("problems = %v, want one under skip.when.approved naming vega", problems)
	}
}

func TestRead_ReadsTwoReviewersInARowEachSkippedOnceItApproved(t *testing.T) {
	// Given review-altair skipping to review-polaris and review-polaris skipping to merge
	dir := skipFactory(t, map[string]string{
		"review-altair":  "tools: [read_pr]\nnext: review-polaris\nskip: { when: { approved: [altair] }, to: review-polaris }",
		"review-polaris": "tools: [read_pr]\nnext: merge\nskip: { when: { approved: [polaris] }, to: merge }",
		"merge":          "next: end",
	})

	// When reading the definition and checking it against the identities altair and polaris
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	problems := definition.CheckIdentities(def, []string{"altair", "polaris"}, nil)

	// Then there are no problems
	if len(problems) != 0 {
		t.Errorf("problems = %v, want none", problems)
	}
}

// skipFactory writes the minimal factory with a build station that starts it and stations, each given as its front
// matter by name.
func skipFactory(t *testing.T, stations map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	for name, front := range stations {
		writeFile(t, dir, "factories/minimal/stations/"+name+".md", "---\n"+front+"\n---\nR.\n")
	}
	writeFile(t, dir, "factories/minimal/stations/build.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n")
	return dir
}

func assertProblemMessage(t *testing.T, err error, file, key, message string) {
	t.Helper()
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	for _, p := range problems {
		if p.File == file && p.Key == key && strings.Contains(p.Message, message) {
			return
		}
	}
	t.Errorf("problems = %v, want one for %s key %q containing %q", problems, file, key, message)
}
