package definition_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/factory"
)

func TestRead_AcceptsEachProvider(t *testing.T) {
	tests := []struct {
		name  string
		front string
	}{
		{name: "no provider", front: "tools: [Bash]\n"},
		{name: "claude", front: "provider: claude\ntools: [Bash]\n"},
		{name: "codex", front: "provider: codex\ntools: [Read, read_pr]\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given an agent station with the provider
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\n"+tc.front+"next: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestStation_RunsOnClaudeWhenNoProviderIsSet(t *testing.T) {
	// Given a station with no provider
	station := factory.Station{}

	// When asking what it runs on
	got := station.RunsOn()

	// Then it is claude
	if got != factory.ProviderClaude {
		t.Errorf("RunsOn() = %q, want %q", got, factory.ProviderClaude)
	}
}

func TestStation_RunsOnTheProviderItSets(t *testing.T) {
	// Given a station with provider codex
	station := factory.Station{Provider: "codex"}

	// When asking what it runs on
	got := station.RunsOn()

	// Then it is codex
	if got != factory.ProviderCodex {
		t.Errorf("RunsOn() = %q, want %q", got, factory.ProviderCodex)
	}
}

func TestRead_RefusesAProviderThatCannotWork(t *testing.T) {
	tests := []struct {
		name  string
		front string
		want  definition.ProblemErrors
	}{
		{
			name:  "unknown provider",
			front: "provider: gpt\nnext: end",
			want:  definition.ProblemErrors{{Key: "provider", Message: "provider must be claude or codex, not gpt"}},
		},
		{
			name:  "an empty provider",
			front: "provider: \"\"\nnext: end",
			want:  definition.ProblemErrors{{Key: "provider", Message: "provider must be claude or codex, not "}},
		},
		{
			name:  "codex with Bash",
			front: "provider: codex\ntools: [Bash]\nnext: end",
			want:  definition.ProblemErrors{{Key: "provider", Message: "provider codex runs read-only, so tools cannot list Bash"}},
		},
		{
			name:  "codex with Edit and Write",
			front: "provider: codex\ntools: [Edit, Write]\nnext: end",
			want: definition.ProblemErrors{
				{Key: "provider", Message: "provider codex runs read-only, so tools cannot list Edit"},
				{Key: "provider", Message: "provider codex runs read-only, so tools cannot list Write"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given an agent station with the provider
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\n"+tc.front+"\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then the problems name provider with the message
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want problems", err)
			}
			for i := range tc.want {
				tc.want[i].File = "factories/minimal/stations/answer.md"
			}
			if diff := cmp.Diff(tc.want, problems); diff != "" {
				t.Errorf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_RefusesAProviderOnAWaitStation(t *testing.T) {
	// Given a front-matter-only wait station with a provider
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/approve.md", "---\nwaits_for: person_approval\nprovider: claude\nnext: end\n---\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then exactly one problem says provider does nothing there
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	want := definition.ProblemErrors{{
		File:    "factories/minimal/stations/approve.md",
		Key:     "provider",
		Message: "a wait station runs no agent, so provider does nothing",
	}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAnEmptyProviderOnAWaitStation(t *testing.T) {
	// Given a front-matter-only wait station whose provider key has no value
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/approve.md", "---\nwaits_for: person_approval\nprovider:\nnext: end\n---\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then exactly one problem says provider does nothing there
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	want := definition.ProblemErrors{{
		File:    "factories/minimal/stations/approve.md",
		Key:     "provider",
		Message: "a wait station runs no agent, so provider does nothing",
	}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAStationListingReviewPRWithoutPostsAs(t *testing.T) {
	// Given a review station listing review_pr with no posts_as
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready }\ntools: [read_pr, review_pr]\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then exactly one problem under posts_as gives the reason
	var problems definition.ProblemErrors
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	want := definition.ProblemErrors{{
		File: "factories/minimal/stations/answer.md",
		Key:  "posts_as",
		Message: "review_pr needs posts_as: GitHub refuses an approve or request_changes review from the login " +
			"that opened the pull request, which the main token is",
	}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_AcceptsAStationListingReviewPRWithPostsAs(t *testing.T) {
	// Given a review station listing review_pr and posting as vega
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready }\ntools: [read_pr, review_pr]\nposts_as: vega\nnext: end\n---\nA.\n")

	// When reading it without a home
	_, err := definition.Read(dir)
	// Then there are no problems
	if err != nil {
		t.Errorf("Read error = %v, want none", err)
	}
}

func TestRead_AcceptsFreshResumeOrNoContext(t *testing.T) {
	tests := []struct {
		name  string
		front string
	}{
		{name: "no context", front: ""},
		{name: "fresh", front: "context: fresh\n"},
		{name: "resume", front: "context: resume\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given an agent station with the context
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\n"+tc.front+"next: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_RefusesAContextOtherThanFreshOrResume(t *testing.T) {
	tests := []struct {
		name    string
		front   string
		message string
	}{
		{name: "a typo", front: "context: resmue\n", message: "context must be fresh or resume, not resmue"},
		{name: "another case", front: "context: Resume\n", message: "context must be fresh or resume, not Resume"},
		{name: "an empty context", front: "context: \"\"\n", message: "context must be fresh or resume, not "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given an agent station with the context
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\n"+tc.front+"next: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then one problem names the station's file, the context key and the allowed values
			var problems definition.ProblemErrors
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want problems", err)
			}
			want := definition.ProblemErrors{{File: "factories/minimal/stations/answer.md", Key: "context", Message: tc.message}}
			if diff := cmp.Diff(want, problems); diff != "" {
				t.Errorf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
