package definition_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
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
	want := &definition.Skip{When: &definition.Requires{Approved: []string{"altair"}}, To: "review"}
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
