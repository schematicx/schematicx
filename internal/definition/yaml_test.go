package definition_test

import (
	"errors"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_ReportsAWronglyShapedValueUnderItsFileAndKey(t *testing.T) {
	// Given a station whose starts_on is a string instead of a map
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: ready\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then one problem names the station's file and the key starts_on
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	var found bool
	for _, p := range problems {
		if p.File == "factories/minimal/stations/answer.md" && p.Key == "starts_on" {
			found = true
		}
	}
	if !found {
		t.Errorf("problems = %q, want one for factories/minimal/stations/answer.md at starts_on", problems)
	}
}
