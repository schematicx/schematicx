package definition_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_NamesTheStationTypeAWronglyShapedValueCannotFill(t *testing.T) {
	cases := []struct {
		name, frontMatter, key, message string
	}{
		{"starts_on", "starts_on: ready\nnext: end\n", "starts_on", "yaml: unmarshal errors:\n  line 1: cannot unmarshal !!str `ready` into definition.StartsOn"},
		{"skip", "starts_on: { label: ready }\nnext: end\nskip: yes\n", "skip", "yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `yes` into definition.Skip"},
		{"tools", "starts_on: { label: ready }\nnext: end\ntools: Bash\n", "tools", "yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `Bash` into []definition.Tool"},
		{"tool settings", "starts_on: { label: ready }\nnext: end\ntools: [{ Bash: x }]\n", "tools", "yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `x` into definition.ToolSettings"},
		{"skip when", "starts_on: { label: ready }\nnext: end\nskip: { when: x, to: end }\n", "skip", "yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `x` into definition.Requires"},
		{"exit requires", "starts_on: { label: ready }\nnext: { to: end, requires: x }\n", "next", "yaml: unmarshal errors:\n  line 2: cannot unmarshal !!str `x` into definition.Requires"},
		{"value with a newline", "starts_on: \"a\\nb\"\nnext: end\n", "starts_on", "yaml: unmarshal errors:\n  line 1: cannot unmarshal !!str `a\nb` into definition.StartsOn"},
		{"duplicate outcome quoting an unmarshal error", "starts_on: { label: ready }\nnext: { \"cannot unmarshal x into definition.fileTool\": end, \"cannot unmarshal x into definition.fileTool\": end }\n", "next", "yaml: unmarshal errors:\n  line 2: mapping key \"cannot unmarshal x into definition.fileTool\" already defined at line 2"},
		{"duplicate outcome named like a file type", "starts_on: { label: ready }\nnext: { definition.fileTool: end, definition.fileTool: end }\n", "next", "yaml: unmarshal errors:\n  line 2: mapping key \"definition.fileTool\" already defined at line 2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Given a station whose value cannot fill the type it is read into
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md", "---\n"+c.frontMatter+"---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then the problem names the type as definition's own exported name
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want problems", err)
			}
			want := definition.Problem{File: "factories/minimal/stations/answer.md", Key: c.key, Message: c.message}
			if !slices.Contains(problems, want) {
				t.Errorf("problems = %q, want %q", problems, want)
			}
		})
	}
}
