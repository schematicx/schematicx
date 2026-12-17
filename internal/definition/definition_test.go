package definition_test

import (
	"errors"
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
		// The default, as the example leaves subissue_done_label out
		SubissueDoneLabel: "factory:subissue-done",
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
subissue_done_label: done-x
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
next: { pass: merge, changes: review }
waits_for: pr_merged
spawns: [merge]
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
		Key:               "feature",
		Name:              "Feature",
		Letter:            "F",
		Color:             "oklch(0.68 0.12 230)",
		Description:       "Features and fixes.",
		Model:             "claude-opus-5-5",
		SubissueDoneLabel: "done-x",
		PRSummary:         "Summarise the PR.\n",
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
				Next:      definition.Next{Outcomes: map[string]string{"pass": "merge", "changes": "review"}},
				WaitsFor:  "pr_merged",
				Spawns:    []string{"merge"},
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

func TestRead_RefusesAStationWithoutFrontMatter(t *testing.T) {
	// Given a station file with no front matter
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/bare.md", "Just a prompt.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the problem names the station file
	assertProblem(t, err, "factories/minimal/stations/bare.md", "")
}

func TestRead_RefusesAFactoryFileWithBadYAML(t *testing.T) {
	// Given a factory.yaml that is not valid YAML
	dir := t.TempDir()
	writeFile(t, dir, "factories/f/factory.yaml", "name: [unclosed\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the problem names the factory file
	assertProblem(t, err, "factories/f/factory.yaml", "")
}

func TestRead_RefusesAFactoryFileWithASecondBrokenDocument(t *testing.T) {
	// Given a valid factory file followed by a second, malformed YAML document
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n---\nname: [unclosed\n")
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the problem names the factory file
	assertProblem(t, err, "factories/minimal/factory.yaml", "")
}

func TestRead_RefusesAStationWithADuplicateKey(t *testing.T) {
	// Given a station whose front matter names next twice
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { manual: true }\nnext: end\nnext: end\n---\nA.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then the problem names the duplicated key
	assertProblem(t, err, "factories/minimal/stations/answer.md", "next")
}

func TestRead_ABadToolStillChecksTheStationsOtherKeys(t *testing.T) {
	// Given a sole manual station whose tool has two keys and whose next names no station
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\ntools: [{Bash: {}, Edit: {}}]\nstarts_on: { manual: true }\nnext: nowhere\n---\nA.\n")

	// When reading the definition
	_, err := definition.Read(dir)

	// Then it reports the tools key and the next key, and nothing else
	var problems definition.Problems
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	var got []string
	for _, p := range problems {
		got = append(got, p.File+":"+p.Key)
	}
	want := []string{"factories/minimal/stations/answer.md:tools", "factories/minimal/stations/answer.md:next"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_RefusesAMalformedFile(t *testing.T) {
	const (
		factoryYAML = "name: Minimal\nletter: M\ncolor: oklch(0.68 0.12 230)\n"
		stationMD   = "---\nstarts_on: { label: ready }\nnext: end\n---\nAnswer it.\n"
	)
	tests := []struct {
		name     string
		files    map[string]string
		wantFile string
		wantKey  string
	}{
		{
			name: "factory missing name",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "letter: M\ncolor: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "name",
		},
		{
			name: "factory missing letter",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "name: Minimal\ncolor: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "letter",
		},
		{
			name: "factory missing color",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "name: Minimal\nletter: M\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "color",
		},
		{
			name: "station missing next",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\n---\nAnswer it.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "next",
		},
		{
			name: "factory with a blank name",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "name: \"\"\nletter: M\ncolor: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "name",
		},
		{
			name: "factory letter longer than two characters",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "name: Minimal\nletter: ABC\ncolor: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "letter",
		},
		{
			name: "factory letter aliased to a long value",
			files: map[string]string{
				"factories/minimal/factory.yaml":       "name: &n Minimal\nletter: *n\ncolor: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "letter",
		},
		{
			name: "station next aliased to a blank value",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\nmodel: &e ''\nnext: *e\n---\nA.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "next",
		},
		{
			name: "station with a null next",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\nnext:\n---\nAnswer it.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "next",
		},
		{
			name: "station with an empty next map",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\nnext: {}\n---\nAnswer it.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "next",
		},
		{
			name: "station with a next map that only merges an empty map",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\nnext: { <<: {} }\n---\nAnswer it.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "next",
		},
		{
			name: "unknown top-level key in factory.yaml",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML + "colour: red\n",
				"factories/minimal/stations/answer.md": stationMD,
			},
			wantFile: "factories/minimal/factory.yaml",
			wantKey:  "colour",
		},
		{
			name: "unknown key in station front matter",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\nnext: end\nwait_for: pr_merged\n---\nA.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "wait_for",
		},
		{
			name: "unknown nested key under starts_on",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { lable: ready, manual: true }\nnext: end\n---\nA.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "starts_on.lable",
		},
		{
			name: "unknown key in create_issue settings",
			files: map[string]string{
				"factories/minimal/factory.yaml":       factoryYAML,
				"factories/minimal/stations/answer.md": "---\nstarts_on: { label: ready }\ntools:\n  - create_issue: { max_opne: 3 }\nnext: end\n---\nA.\n",
			},
			wantFile: "factories/minimal/stations/answer.md",
			wantKey:  "tools.create_issue.max_opne",
		},
		{
			name: "factory folder not in kebab-case",
			files: map[string]string{
				"factories/MyFactory/factory.yaml":       factoryYAML,
				"factories/MyFactory/stations/answer.md": stationMD,
			},
			wantFile: "factories/MyFactory",
			wantKey:  "MyFactory",
		},
		{
			name: "station file not in kebab-case",
			files: map[string]string{
				"factories/minimal/factory.yaml":           factoryYAML,
				"factories/minimal/stations/Build_Step.md": stationMD,
			},
			wantFile: "factories/minimal/stations/Build_Step.md",
			wantKey:  "Build_Step",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given the minimal definition with one fault
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}

			// When reading it
			_, err := definition.Read(dir)

			// Then it reports exactly that one problem, naming the file and the key
			var problems definition.Problems
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			if problems[0].File != tt.wantFile || problems[0].Key != tt.wantKey {
				t.Errorf("problem = %s:%s, want %s:%s", problems[0].File, problems[0].Key, tt.wantFile, tt.wantKey)
			}
		})
	}
}

func TestRead_RefusesAnInconsistentFactory(t *testing.T) {
	const factoryYAML = "name: Feature\nletter: F\ncolor: red\n"
	tests := []struct {
		name     string
		files    map[string]string
		wantFile string
		wantKey  string
	}{
		{
			name: "next names a station that does not exist",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: nowhere\n---\nB.\n",
			},
			wantFile: "factories/feature/stations/build.md",
			wantKey:  "next",
		},
		{
			name: "map next names a station that does not exist",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: { pass: nowhere }\n---\nB.\n",
			},
			wantFile: "factories/feature/stations/build.md",
			wantKey:  "next.pass",
		},
		{
			name: "no station starts the factory",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/build.md": "---\nnext: end\n---\nB.\n",
			},
			wantFile: "factories/feature/factory.yaml",
			wantKey:  "starts_on",
		},
		{
			name: "the only station's schedule is blank",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/build.md": "---\nstarts_on: { schedule: '   ' }\nnext: end\n---\nB.\n",
			},
			wantFile: "factories/feature/factory.yaml",
			wantKey:  "starts_on",
		},
		{
			name: "two stations of one factory start on the same label",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/a.md":     "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n",
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n",
			},
			wantFile: "factories/feature/stations/build.md",
			wantKey:  "starts_on.label",
		},
		{
			name: "two factories share a letter",
			files: map[string]string{
				"factories/feature/factory.yaml":      factoryYAML,
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n",
				"factories/fix/factory.yaml":          "name: Fix\nletter: F\ncolor: blue\n",
				"factories/fix/stations/build.md":     "---\nstarts_on: { label: fix }\nnext: end\n---\nB.\n",
			},
			wantFile: "factories/fix/factory.yaml",
			wantKey:  "letter",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a definition whose files are each well formed but disagree with each other
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}

			// When reading it
			_, err := definition.Read(dir)

			// Then it reports exactly that one problem, naming the file and the key
			var problems definition.Problems
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			if problems[0].File != tt.wantFile || problems[0].Key != tt.wantKey {
				t.Errorf("problem = %s:%s, want %s:%s", problems[0].File, problems[0].Key, tt.wantFile, tt.wantKey)
			}
		})
	}
}

func TestRead_DuplicateLabelNamesTheOtherStation(t *testing.T) {
	// Given two stations of one factory that start on the same label
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/first.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")
	writeFile(t, dir, "factories/minimal/stations/second.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then the problem on the second station names the first
	var problems definition.Problems
	if !errors.As(err, &problems) || len(problems) != 1 || !strings.Contains(problems[0].Message, "first") {
		t.Errorf("Read error = %v, want one problem naming station first", err)
	}
}

func TestRead_DuplicateLetterNamesTheOtherFactory(t *testing.T) {
	// Given two factories with the letter F
	dir := t.TempDir()
	writeFile(t, dir, "factories/feature/factory.yaml", "name: Feature\nletter: F\ncolor: red\n")
	writeFile(t, dir, "factories/feature/stations/a.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")
	writeFile(t, dir, "factories/fix/factory.yaml", "name: Fix\nletter: F\ncolor: red\n")
	writeFile(t, dir, "factories/fix/stations/a.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then the problem on the second factory names the first
	var problems definition.Problems
	if !errors.As(err, &problems) || len(problems) != 1 || !strings.Contains(problems[0].Message, "feature") {
		t.Errorf("Read error = %v, want one problem naming factory feature", err)
	}
}

func TestRead_RefusesLettersThatDifferOnlyInCase(t *testing.T) {
	// Given factory feature with the letter g and factory fix with the letter G
	dir := t.TempDir()
	writeFile(t, dir, "factories/feature/factory.yaml", "name: Feature\nletter: g\ncolor: red\n")
	writeFile(t, dir, "factories/feature/stations/a.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")
	writeFile(t, dir, "factories/fix/factory.yaml", "name: Fix\nletter: G\ncolor: red\n")
	writeFile(t, dir, "factories/fix/stations/a.md", "---\nstarts_on: { manual: true }\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then one letter problem names factory feature
	var problems definition.Problems
	if !errors.As(err, &problems) || len(problems) != 1 || problems[0].Key != "letter" ||
		!strings.Contains(problems[0].Message, "feature") {
		t.Errorf("Read error = %v, want one letter problem naming factory feature", err)
	}
}

func TestRead_AcceptsAConsistentFactory(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "next is end",
			files: map[string]string{
				"factories/feature/factory.yaml":      "name: Feature\nletter: F\ncolor: red\n",
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n",
			},
		},
		{
			name: "map next names existing stations and end",
			files: map[string]string{
				"factories/feature/factory.yaml":       "name: Feature\nletter: F\ncolor: red\n",
				"factories/feature/stations/build.md":  "---\nstarts_on: { label: ready }\nnext: review\n---\nB.\n",
				"factories/feature/stations/review.md": "---\nnext: { pass: end, changes: build, again: review }\n---\nR.\n",
			},
		},
		{
			name: "started only by a schedule",
			files: map[string]string{
				"factories/feature/factory.yaml":      "name: Feature\nletter: F\ncolor: red\n",
				"factories/feature/stations/build.md": "---\nstarts_on: { schedule: \"@hourly\" }\nnext: end\n---\nB.\n",
			},
		},
		{
			name: "started only by hand",
			files: map[string]string{
				"factories/feature/factory.yaml":      "name: Feature\nletter: F\ncolor: red\n",
				"factories/feature/stations/build.md": "---\nstarts_on: { manual: true }\nnext: end\n---\nB.\n",
			},
		},
		{
			name: "same label in two factories",
			files: map[string]string{
				"factories/feature/factory.yaml":      "name: Feature\nletter: F\ncolor: red\n",
				"factories/feature/stations/build.md": "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n",
				"factories/fix/factory.yaml":          "name: Fix\nletter: X\ncolor: blue\n",
				"factories/fix/stations/build.md":     "---\nstarts_on: { label: ready }\nnext: end\n---\nB.\n",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a consistent definition
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_RefusesAPushingToolWithoutAWorktree(t *testing.T) {
	for _, tool := range []string{"open_pr", "push_branch"} {
		t.Run(tool, func(t *testing.T) {
			// Given a station that lists the tool but none of Edit, Write or Bash
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/ship.md",
				"---\nstarts_on: { label: ready }\ntools: [Read, "+tool+"]\nnext: end\n---\nS.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names the station file and tools
			var problems definition.Problems
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			want := definition.Problem{
				File:    "factories/minimal/stations/ship.md",
				Key:     "tools",
				Message: tool + " needs a worktree: add Edit, Write or Bash",
			}
			if diff := cmp.Diff(want, problems[0]); diff != "" {
				t.Errorf("problem mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsAPushingToolWithAWorktree(t *testing.T) {
	for _, tools := range []string{"[Bash, open_pr]", "[Edit, push_branch]", "[Write, open_pr, push_branch]"} {
		t.Run(tools, func(t *testing.T) {
			// Given a station that lists a pushing tool and a tool that needs a worktree
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/ship.md",
				"---\nstarts_on: { label: ready }\ntools: "+tools+"\nnext: end\n---\nS.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_AcceptsEachImplementedWaitsForValue(t *testing.T) {
	for _, value := range []string{"pr_merged", "person_approval", "person_reply"} {
		t.Run(value, func(t *testing.T) {
			// Given an agent station that waits for the value
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\nwaits_for: "+value+"\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_RefusesAWaitsForValueItCannotWaitFor(t *testing.T) {
	tests := []struct {
		value       string
		wantMessage string
	}{
		{value: "spec_pr_merged", wantMessage: "spec_pr_merged is not implemented yet"},
		{value: "spec_pr_approved", wantMessage: "spec_pr_approved is not implemented yet"},
		{value: "coffee", wantMessage: "unknown value coffee: use pr_merged, person_approval, person_reply"},
	}
	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			// Given an agent station that waits for the value
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { label: ready }\nwaits_for: "+tc.value+"\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names waits_for with the message
			var problems definition.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want problems", err)
			}
			want := definition.Problems{{File: "factories/minimal/stations/answer.md", Key: "waits_for", Message: tc.wantMessage}}
			if diff := cmp.Diff(want, problems); diff != "" {
				t.Errorf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsAWaitStationWithOneNext(t *testing.T) {
	for _, next := range []string{"merge", "end"} {
		t.Run(next, func(t *testing.T) {
			// Given a front-matter-only station that waits for a person and goes on to one station
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nA.\n")
			writeFile(t, dir, "factories/minimal/stations/approve.md", "---\nwaits_for: person_approval\nnext: "+next+"\n---\n")
			writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nnext: end\n---\nM.\n")

			// When reading it
			def, err := definition.Read(dir)
			// Then there are no problems and approve is a wait station
			if err != nil {
				t.Fatalf("Read error = %v, want none", err)
			}
			if !def.Factories[0].Stations[1].IsWaitStation() {
				t.Errorf("approve IsWaitStation = false, want true")
			}
		})
	}
}

func TestRead_RefusesAWaitStationWithAgentSettings(t *testing.T) {
	tests := []struct {
		name    string
		front   string
		wantKey string
	}{
		{name: "an outcome map", front: "next: { pass: merge, fail: end }", wantKey: "next"},
		{name: "tools", front: "tools: [Bash]\nnext: merge", wantKey: "tools"},
		{name: "starts_on", front: "starts_on: { manual: true }\nnext: merge", wantKey: "starts_on"},
		{name: "a starts_on schedule", front: "starts_on: { schedule: \"@daily\" }\nnext: merge", wantKey: "starts_on"},
		{name: "model", front: "model: claude-sonnet-5-5\nnext: merge", wantKey: "model"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given a front-matter-only wait station with the setting
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: approve\n---\nA.\n")
			writeFile(t, dir, "factories/minimal/stations/approve.md", "---\nwaits_for: person_approval\n"+tc.front+"\n---\n")
			writeFile(t, dir, "factories/minimal/stations/merge.md", "---\nnext: end\n---\nM.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names the key and says a wait station has no agent
			var problems definition.Problems
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			got := problems[0]
			if got.File != "factories/minimal/stations/approve.md" || got.Key != tc.wantKey ||
				!strings.Contains(got.Message, "a wait station has no agent") {
				t.Errorf("problem = %+v, want approve.md, key %s, a wait station has no agent", got, tc.wantKey)
			}
		})
	}
}

func TestRead_AcceptsAnAgentStationThatWaitsAndHasOutcomes(t *testing.T) {
	// Given a station with a prompt, tools, waits_for and an outcome map
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready }\ntools: [Bash]\nwaits_for: pr_merged\nnext: { pass: end, fail: answer }\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)
	// Then there are no problems
	if err != nil {
		t.Errorf("Read error = %v, want none", err)
	}
}

func TestRead_RefusesSpawnsThatCannotWork(t *testing.T) {
	tests := []struct {
		name        string
		station     string
		front       string
		wantKey     string
		wantMessage string
	}{
		{
			name:        "spawning itself",
			station:     "answer",
			front:       "starts_on: { label: ready }\nspawns: [answer]\nnext: end",
			wantKey:     "spawns",
			wantMessage: "answer spawns itself: list other stations",
		},
		{
			name:        "an unknown target",
			station:     "answer",
			front:       "starts_on: { label: ready }\nspawns: [missing]\nnext: end",
			wantKey:     "spawns",
			wantMessage: "no station missing in factory minimal",
		},
		{
			name:        "a wait-station target",
			station:     "answer",
			front:       "starts_on: { label: ready }\nspawns: [approve]\nnext: end",
			wantKey:     "spawns",
			wantMessage: "approve is a wait station: it has no agent to spawn",
		},
		{
			name:        "a wait station with spawns",
			station:     "approve",
			front:       "waits_for: person_approval\nspawns: [merge]\nnext: end",
			wantKey:     "spawns",
			wantMessage: "a wait station has no agent to spawn helpers",
		},
		{
			name:        "a duplicate target",
			station:     "answer",
			front:       "starts_on: { label: ready }\nspawns: [merge, merge]\nnext: end",
			wantKey:     "spawns",
			wantMessage: "merge is listed more than once",
		},
		{
			name:        "spawn under tools",
			station:     "answer",
			front:       "starts_on: { label: ready }\ntools: [spawn]\nnext: end",
			wantKey:     "tools",
			wantMessage: "spawn comes with spawns: list the stations under spawns instead",
		},
		{
			name:        "wait under tools",
			station:     "answer",
			front:       "starts_on: { label: ready }\ntools: [wait]\nnext: end",
			wantKey:     "tools",
			wantMessage: "wait comes with spawns: list the stations under spawns instead",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Given a factory with an agent station answer, a wait station approve and an agent station merge
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			files := map[string]string{
				"answer":  "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n",
				"approve": "---\nwaits_for: person_approval\nnext: end\n---\n",
				"merge":   "---\nnext: end\n---\nM.\n",
			}
			body := "A.\n"
			if tc.station == "approve" {
				body = ""
			}
			files[tc.station] = "---\n" + tc.front + "\n---\n" + body
			for name, content := range files {
				writeFile(t, dir, "factories/minimal/stations/"+name+".md", content)
			}

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names the station's file, the key and the message
			var problems definition.Problems
			if !errors.As(err, &problems) {
				t.Fatalf("Read error = %v, want Problems", err)
			}
			want := definition.Problems{{
				File:    "factories/minimal/stations/" + tc.station + ".md",
				Key:     tc.wantKey,
				Message: tc.wantMessage,
			}}
			if diff := cmp.Diff(want, problems); diff != "" {
				t.Errorf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsAStationThatSpawnsTwoAgentStations(t *testing.T) {
	// Given a station that spawns review and implement, both agent stations
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/build.md",
		"---\nstarts_on: { label: ready }\nspawns: [review, implement]\nnext: end\n---\nB.\n")
	writeFile(t, dir, "factories/minimal/stations/review.md", "---\nnext: end\n---\nR.\n")
	writeFile(t, dir, "factories/minimal/stations/implement.md", "---\nnext: end\n---\nI.\n")

	// When reading it
	_, err := definition.Read(dir)
	// Then there are no problems
	if err != nil {
		t.Errorf("Read error = %v, want none", err)
	}
}

func TestRead_ReportsEveryProblemAcrossFiles(t *testing.T) {
	// Given a definition with a fault in factory.yaml and another in a station
	dir := t.TempDir()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\n")
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then both problems are reported
	var problems definition.Problems
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	want := definition.Problems{
		{File: "factories/minimal/factory.yaml", Key: "color", Message: "required key is missing"},
		{File: "factories/minimal/stations/answer.md", Key: "next", Message: "required key is missing"},
	}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Errorf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestRead_ReadsStationsInAFolderWhoseNameHasGlobCharacters(t *testing.T) {
	// Given the minimal definition in a folder named def[1]
	dir := filepath.Join(t.TempDir(), "def[1]")
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md", "---\nstarts_on: { label: ready }\nnext: end\n---\nA.\n")

	// When reading it
	def, err := definition.Read(dir)
	// Then its station is read
	if err != nil {
		t.Fatalf("Read error = %v, want none", err)
	}
	if got := len(def.Factories[0].Stations); got != 1 {
		t.Errorf("stations = %d, want 1", got)
	}
}

func assertProblem(t *testing.T, err error, file, key string) {
	t.Helper()
	var problems definition.Problems
	if !errors.As(err, &problems) {
		t.Fatalf("Read error = %v, want problems", err)
	}
	for _, p := range problems {
		if p.File == file && p.Key == key {
			return
		}
	}
	t.Errorf("problems = %v, want one for %s key %q", problems, file, key)
}

func writeMinimalFactory(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, dir, "factories/minimal/factory.yaml", "name: Minimal\nletter: M\ncolor: red\n")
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

func TestRead_RefusesABadScheduleWithItsMessage(t *testing.T) {
	tests := []struct {
		name     string
		schedule string
		want     string
	}{
		{
			name: "four fields", schedule: "0 9 * *",
			want: `starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "0 9 * *"`,
		},
		{
			name: "an unknown macro", schedule: "@often",
			want: `starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "@often"`,
		},
		{
			name: "not cron", schedule: "0 25 * * *",
			want: `starts_on schedule is not a valid cron string "0 25 * * *": hour 25 is out of range 0-23`,
		},
		{name: "never fires", schedule: "0 0 30 2 *", want: `starts_on schedule "0 0 30 2 *" never runs`},
		{
			name: "every minute", schedule: "* * * * *",
			want: `starts_on schedule "* * * * *" can run twice within 1 minutes; the minimum gap between runs is 5 minutes`,
		},
		{
			name: "a short uneven gap", schedule: "0,3 * * * *",
			want: `starts_on schedule "0,3 * * * *" can run twice within 3 minutes; the minimum gap between runs is 5 minutes`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a station that starts on the schedule
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { schedule: \""+tt.schedule+"\" }\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)

			// Then exactly one problem names starts_on.schedule with the message
			var problems definition.Problems
			if !errors.As(err, &problems) || len(problems) != 1 {
				t.Fatalf("Read error = %v, want exactly one problem", err)
			}
			want := definition.Problem{File: "factories/minimal/stations/answer.md", Key: "starts_on.schedule", Message: tt.want}
			if diff := cmp.Diff(want, problems[0]); diff != "" {
				t.Errorf("problem (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRead_AcceptsAScheduleThatRunsAtMostEveryFiveMinutes(t *testing.T) {
	for _, text := range []string{"*/5 * * * *", "@daily", "0 9 * * MON-FRI"} {
		t.Run(text, func(t *testing.T) {
			// Given a station that starts on the schedule, on one repo
			dir := t.TempDir()
			writeMinimalFactory(t, dir)
			writeFile(t, dir, "factories/minimal/stations/answer.md",
				"---\nstarts_on: { schedule: \""+text+"\", repos: [acme/widgets] }\nnext: end\n---\nA.\n")

			// When reading it
			_, err := definition.Read(dir)
			// Then there are no problems
			if err != nil {
				t.Errorf("Read error = %v, want none", err)
			}
		})
	}
}

func TestRead_RefusesReposWithoutASchedule(t *testing.T) {
	// Given a station that names repos but starts on a label
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { label: ready, repos: [acme/widgets] }\nnext: end\n---\nA.\n")

	// When reading it
	_, err := definition.Read(dir)

	// Then exactly one problem names starts_on.repos
	var problems definition.Problems
	if !errors.As(err, &problems) || len(problems) != 1 {
		t.Fatalf("Read error = %v, want exactly one problem", err)
	}
	if problems[0].Key != "starts_on.repos" || !strings.Contains(problems[0].Message, "schedule") {
		t.Errorf("problem = %+v, want key starts_on.repos saying it needs a schedule", problems[0])
	}
}

func TestCheckRepos_RefusesARepoTheServerDoesNotServe(t *testing.T) {
	// Given a scheduled station on a served and an unserved repo
	dir := t.TempDir()
	writeMinimalFactory(t, dir)
	writeFile(t, dir, "factories/minimal/stations/answer.md",
		"---\nstarts_on: { schedule: \"@daily\", repos: [Acme/Widgets, acme/other] }\nnext: end\n---\nA.\n")
	def, err := definition.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	// When checking it against a server that serves only acme/widgets
	problems := definition.CheckRepos(def, []string{"acme/widgets"})

	// Then only the unserved repo is refused, by name
	if len(problems) != 1 || problems[0].Key != "starts_on.repos" || !strings.Contains(problems[0].Message, "acme/other") ||
		problems[0].File != "factories/minimal/stations/answer.md" {
		t.Errorf("problems = %v, want one naming acme/other under starts_on.repos", problems)
	}
}
