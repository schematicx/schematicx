package repoyaml_test

import (
	"strings"
	"testing"
	"time"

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
		{
			name: "a review_request with every key",
			data: "review_request:\n  comment: '@coderabbitai review'\n  reviewer: coderabbitai[bot]\n  every: 30m\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person", ReviewRequest: &repoyaml.ReviewRequest{
				Comment: "@coderabbitai review", Reviewer: "coderabbitai[bot]", Every: 30 * time.Minute, Tries: 6,
			}},
		},
		{
			name: "a review_request with two tries",
			data: "review_request: {comment: please review, reviewer: alice, tries: 2}\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person", ReviewRequest: &repoyaml.ReviewRequest{
				Comment: "please review", Reviewer: "alice", Every: time.Hour, Tries: 2,
			}},
		},
		{
			name: "a review_request without every",
			data: "review_request:\n  comment: '@coderabbitai review'\n  reviewer: coderabbitai[bot]\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person", ReviewRequest: &repoyaml.ReviewRequest{
				Comment: "@coderabbitai review", Reviewer: "coderabbitai[bot]", Every: time.Hour, Tries: 6,
			}},
		},
		{
			name: "a review_request every minute",
			data: "review_request: {comment: please review, reviewer: alice, every: 1m}\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person", ReviewRequest: &repoyaml.ReviewRequest{
				Comment: "please review", Reviewer: "alice", Every: time.Minute, Tries: 6,
			}},
		},
		{
			name: "a review_request every fraction of a second, rounded up to whole seconds",
			data: "review_request: {comment: please review, reviewer: alice, every: 1m0.5s}\n",
			want: repoyaml.Settings{Review: "person_approval", Merge: "person", ReviewRequest: &repoyaml.ReviewRequest{
				Comment: "please review", Reviewer: "alice", Every: 61 * time.Second, Tries: 6,
			}},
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
			want: "unknown setting automerge (known: check, merge, review, review_request)",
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
		{
			name: "a review_request that is text", data: "review_request: '@coderabbitai review'\n",
			want: "review_request must be a mapping",
		},
		{
			name: "a review_request without a comment", data: "review_request: {reviewer: alice}\n",
			want: "review_request needs a comment",
		},
		{
			name: "a review_request with a blank comment", data: "review_request: {comment: '  ', reviewer: alice}\n",
			want: "review_request comment must be non-blank text",
		},
		{
			name: "a review_request with a list as comment", data: "review_request: {comment: [a], reviewer: alice}\n",
			want: "review_request comment must be non-blank text",
		},
		{
			name: "a review_request without a reviewer", data: "review_request: {comment: please review}\n",
			want: "review_request needs a reviewer",
		},
		{
			name: "a review_request with a blank reviewer", data: "review_request: {comment: please review, reviewer: ''}\n",
			want: "review_request reviewer must be non-blank text",
		},
		{
			name: "a review_request with a bad duration",
			data: "review_request: {comment: please review, reviewer: alice, every: often}\n",
			want: "review_request every must be a duration such as 30m or 1h, not often",
		},
		{
			name: "a review_request more often than a minute",
			data: "review_request: {comment: please review, reviewer: alice, every: 30s}\n",
			want: "review_request every must be at least 1m, not 30s",
		},
		{
			name: "a review_request less often than a week",
			data: "review_request: {comment: please review, reviewer: alice, every: 2562047h47m16s}\n",
			want: "review_request every must be at most 168h, not 2562047h47m16s",
		},
		{
			name: "a review_request with an unknown key",
			data: "review_request: {comment: please review, reviewer: alice, attempts: 3}\n",
			want: "review_request: unknown setting attempts (known: comment, every, reviewer, tries)",
		},
		{
			name: "a review_request with no tries", data: "review_request: {comment: please review, reviewer: alice, tries: 0}\n",
			want: "review_request tries must be a positive whole number, not 0",
		},
		{
			name: "a review_request with negative tries",
			data: "review_request: {comment: please review, reviewer: alice, tries: -1}\n",
			want: "review_request tries must be a positive whole number, not -1",
		},
		{
			name: "a review_request with tries as text",
			data: "review_request: {comment: please review, reviewer: alice, tries: often}\n",
			want: "review_request tries must be a positive whole number, not often",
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
