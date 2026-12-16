package definition_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
)

func TestRead_ReadsTheMinimalExample(t *testing.T) {
	// Given the minimal example in the repo
	dir := filepath.Join("..", "..", "examples", "minimal")

	// When reading it
	got, err := definition.Read(dir)
	// Then it holds one factory with one station that starts on a label and ends
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := definition.Definition{Factories: []definition.Factory{{
		Key:    "minimal",
		Name:   "Minimal",
		Letter: "M",
		Color:  "oklch(0.68 0.12 230)",
		Stations: []definition.Station{{
			Name:     "answer",
			StartsOn: definition.StartsOn{Label: "ready"},
			Next:     definition.Next{Station: "end"},
			Prompt:   "Read the issue and answer it in a short summary.\n",
		}},
	}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Read mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_ReadsEveryKeyOfTheFormat(t *testing.T) {
	// Given a definition that sets every key of docs/definition.md
	dir := t.TempDir()
	writeFile(t, dir, "factories/feature/factory.yaml", `name: Feature
letter: F
color: oklch(0.68 0.12 230)
description: Features and fixes.
model: claude-opus-5-5
`)
	writeFile(t, dir, "factories/feature/pr-summary.md", "Summarise the PR.\n")
	writeFile(t, dir, "factories/feature/stations/review.md", `---
starts_on:
  label: ready
  schedule: "@hourly"
  repos: [owner/repo]
  manual: true
tools:
  - Bash
  - create_issue: { max_open: 3, approval: none, into: feature }
next: { pass: merge, changes: build }
waits_for: spec_pr_merged
spawns: [implement]
context: resume
model: claude-sonnet-5-5
time_limit: 2h
max_visits: 3
---
The prompt.
`)
	writeFile(t, dir, "factories/feature/stations/merge.md", "---\nnext: end\n---\nMerge it.\n")

	// When reading it
	got, err := definition.Read(dir)
	// Then every value is in the result, stations sorted by name
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	want := definition.Definition{Factories: []definition.Factory{{
		Key:         "feature",
		Name:        "Feature",
		Letter:      "F",
		Color:       "oklch(0.68 0.12 230)",
		Description: "Features and fixes.",
		Model:       "claude-opus-5-5",
		PRSummary:   "Summarise the PR.\n",
		Stations: []definition.Station{
			{
				Name:   "merge",
				Next:   definition.Next{Station: "end"},
				Prompt: "Merge it.\n",
			},
			{
				Name: "review",
				StartsOn: definition.StartsOn{
					Label:    "ready",
					Schedule: "@hourly",
					Repos:    []string{"owner/repo"},
					Manual:   true,
				},
				Tools: []definition.Tool{
					{Name: "Bash"},
					{Name: "create_issue", Settings: definition.ToolSettings{MaxOpen: 3, Approval: "none", Into: "feature"}},
				},
				Next:      definition.Next{Outcomes: map[string]string{"pass": "merge", "changes": "build"}},
				WaitsFor:  "spec_pr_merged",
				Spawns:    []string{"implement"},
				Context:   "resume",
				Model:     "claude-sonnet-5-5",
				TimeLimit: 2 * time.Hour,
				MaxVisits: 3,
				Prompt:    "The prompt.\n",
			},
		},
	}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Read mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_FailsNamingTheMissingFolder(t *testing.T) {
	// Given a folder that does not exist
	dir := filepath.Join(t.TempDir(), "does-not-exist")

	// When reading it
	_, err := definition.Read(dir)

	// Then the error names the folder
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("Read error = %v, want one naming %s", err, dir)
	}
}

func TestRead_FailsNamingAStationWithoutFrontMatter(t *testing.T) {
	// Given a station file with no front matter
	dir := t.TempDir()
	writeFile(t, dir, "factories/f/factory.yaml", "name: F\n")
	writeFile(t, dir, "factories/f/stations/bare.md", "Just a prompt.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the error names the station file
	want := filepath.Join(dir, "factories", "f", "stations", "bare.md")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Read error = %v, want one naming %s", err, want)
	}
}

func TestRead_FailsNamingAFactoryFileWithBadYAML(t *testing.T) {
	// Given a factory.yaml that is not valid YAML
	dir := t.TempDir()
	writeFile(t, dir, "factories/f/factory.yaml", "name: [unclosed\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the error names the factory file
	want := filepath.Join(dir, "factories", "f", "factory.yaml")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Read error = %v, want one naming %s", err, want)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
