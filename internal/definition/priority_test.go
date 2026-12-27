package definition_test

import (
	"errors"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_ReadsAStationsPriority(t *testing.T) {
	tests := []struct {
		name  string
		front string
		want  int
	}{
		{name: "left out", front: "", want: 0},
		{name: "zero", front: "priority: 0\n", want: 0},
		{name: "ten", front: "priority: 10\n", want: 10},
		{name: "the largest", front: "priority: 9007199254740991\n", want: 9007199254740991},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose front matter has the priority
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\n"+tt.front+"next: end\n---\nA.\n")

			// When reading it
			def, err := definition.Read(dir)
			// Then it passes and the station holds that priority
			if err != nil {
				t.Fatalf("Read error = %v, want none", err)
			}
			if got := def.Factories[0].Stations[0].Priority; got != tt.want {
				t.Errorf("priority = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRead_RefusesAPriorityThatIsNotAWholeNumberFrom0(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "negative", value: "-1"},
		{name: "fraction", value: "1.5"},
		{name: "text", value: "high"},
		{name: "above the largest a JSON number keeps exactly", value: "9007199254740992"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station whose front matter has the priority
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\npriority: "+tt.value+"\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then it reports exactly one problem, naming the station's file and the priority key
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			want := "factories/minimal/stations/answer.md:priority"
			if got := problems[0].File + ":" + problems[0].Key; got != want {
				t.Errorf("problem = %s, want %s", got, want)
			}
		})
	}
}
