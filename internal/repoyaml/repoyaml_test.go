package repoyaml_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/repoyaml"
)

// Recreates the repo.yaml cases of YamlDefinitionReaderTest of the old engine at 723c29a5.

func TestParse_ReadsTheSettingsFillingTheDefaultsForWhatIsLeftOut(t *testing.T) {
	tests := []struct {
		name string
		data string
		want repoyaml.Settings
	}{
		{name: "an empty file", data: "", want: repoyaml.Settings{Review: "person_approval", Merge: "person"}},
		{name: "only a comment", data: "# nothing set\n", want: repoyaml.Settings{Review: "person_approval", Merge: "person"}},
		{name: "a null document", data: "~\n", want: repoyaml.Settings{Review: "person_approval", Merge: "person"}},
		{
			name: "only a check", data: "check: [make, check]\n",
			want: repoyaml.Settings{Check: []string{"make", "check"}, Review: "person_approval", Merge: "person"},
		},
		{
			name: "every setting", data: "check:\n  - go\n  - test\n  - ./...\nreview: none\nmerge: factory\n",
			want: repoyaml.Settings{Check: []string{"go", "test", "./..."}, Review: "none", Merge: "factory"},
		},
		{
			name: "review person_approval and merge person written out", data: "review: person_approval\nmerge: person\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the case's repo.yaml

			// When parsing it
			got, err := repoyaml.Parse("acme/widgets", []byte(tt.data))
			// Then it gives the case's settings
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("settings (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParse_RejectsAnInvalidFileNamingTheRepoAndWhatIsWrong(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{name: "broken YAML", data: "check: [make\n", want: "not valid YAML: "},
		{name: "a list at the top", data: "- make\n", want: "must be a mapping"},
		{name: "text at the top", data: "merge factory\n", want: "must be a mapping"},
		{
			name: "an unknown setting", data: "merge: person\nautomerge: true\n",
			want: "unknown setting automerge (known: check, merge, review)",
		},
		{name: "a check that is text", data: "check: make check\n", want: "check must be a list of text"},
		{name: "a check holding a number", data: "check: [make, 3]\n", want: "check must be a list of text"},
		{name: "a check holding a list", data: "check: [[make]]\n", want: "check must be a list of text"},
		{name: "an empty check", data: "check: []\n", want: "check must not be empty or blank"},
		{name: "a check with a blank word", data: "check: [make, '  ']\n", want: "check must not be empty or blank"},
		{name: "an unknown review", data: "review: maybe\n", want: "review must be person_approval or none, not maybe"},
		{
			name: "a review that is a list", data: "review: [none]\n",
			want: "review must be person_approval or none, not a list",
		},
		{name: "an unknown merge", data: "merge: anyone\n", want: "merge must be person or factory, not anyone"},
		{
			name: "a merge that is a mapping", data: "merge: {by: factory}\n",
			want: "merge must be person or factory, not a mapping",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the case's invalid repo.yaml of acme/widgets

			// When parsing it
			_, err := repoyaml.Parse("acme/widgets", []byte(tt.data))

			// Then it fails with the case's reason after the repo and the file
			want := "acme/widgets .factory/repo.yaml: " + tt.want
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("Parse error = %v, want one starting %q", err, want)
			}
		})
	}
}
