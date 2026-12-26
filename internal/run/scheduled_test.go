package run_test

import (
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

// Recreates ScheduledRunsTest of the old engine: a work item a station's schedule made runs like an issue's.

// newScheduledFixture is newFixture with G-1 an item station implement's schedule made on acme/widgets, which has no
// issue and no body.
func newScheduledFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixtureForItem(t, "", workitem.WorkItem{
		Factory: "gizmo", Letter: "G", Repo: "acme/widgets", Title: "Sweep stale branches", ScheduledBy: "implement",
		IssueCreatedAt: now.Add(-time.Minute), Station: "implement", CreatedAt: now.Add(-time.Minute),
	}, nil)
	f.runner.Definition.Current().Factories[0].Stations[0].StartsOn = definition.StartsOn{
		Schedule: "@daily", Repos: []string{"acme/widgets"},
	}
	return f
}

func TestRunOnce_EndsAScheduledItemDoneAtEndWithNoIssueCall(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1 at a station with create_subissue, a labeler, a GitHub, and a claude that calls
	// create_subissue and then finish
	f := newScheduledFixture(t)
	f.runner.Definition.Current().Factories[0].Stations[0].Tools = []definition.Tool{{Name: "create_subissue"}}
	labels := &fakeLabeler{}
	f.runner.Labels = labels
	gh := newSubIssuesGitHub()
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	f.runner.SubIssues = &github.Client{BaseURL: server.URL, HTTP: server.Client(), Tokens: staticToken("t")}

	// When the runner runs it
	answers := createSubissueRun(t, f, subissueArgs("Add the label"))

	// Then its run ended done to end, it is no longer open, create_subissue was refused, and nothing reached GitHub
	d := detail(t, f.store)
	if d.Run == nil || d.Run.Status != run.Done || d.Run.Finish.Next != run.End {
		t.Errorf("run = %+v, want done to end", d.Run)
	}
	open, err := f.store.HasOpenScheduled(t.Context(), "gizmo", "implement", "acme/widgets")
	if err != nil || open {
		t.Errorf("HasOpenScheduled = %t, %v; want false", open, err)
	}
	if !answers[0].IsError || answers[0].Content[0].Text != "This work item has no GitHub issue." {
		t.Errorf("create_subissue = %+v, want This work item has no GitHub issue.", answers[0])
	}
	if calls := labels.recorded(); len(calls) != 0 {
		t.Errorf("label calls = %q, want none", calls)
	}
	if writes := gh.writes(); len(writes) != 0 {
		t.Errorf("GitHub writes = %v, want none", writes)
	}
}

func TestRunOnce_KeepsAScheduledItemsStationAndNoIssueOnceItEnds(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1 and a claude that calls finish
	f := newScheduledFixture(t)
	fakeClaude(t, f.runner, "")

	// When the runner runs it
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the store still reads it back scheduled by implement with no issue
	items, err := f.store.ListWorkItems(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].ScheduledBy != "implement" || items[0].Issue != 0 {
		t.Errorf("work items = %+v, want one scheduled by implement with issue 0", items)
	}
}

func TestRunOnce_GivesAScheduledItemsAgentTheStationPromptAndTitleWithoutAModelOrBody(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1 in a factory and at a station without a model, and a claude that records how it was run
	f := newScheduledFixture(t)
	f.runner.Definition.Current().Factories[0].Model = ""
	called := recordClaude(t, f.runner)

	// When the runner runs it
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the prompt is the station prompt and an <issue> block with only the title, then how to finish, with the station's tools
	// and no --model
	call := called()
	prompt := "Build what the issue asks for.\n\n<issue>\nSweep stale branches\n</issue>\n\n## How to finish"
	if got := flagValue(t, call.args, "-p"); !strings.HasPrefix(got, prompt) {
		t.Errorf("prompt = %q, want it to start with %q", got, prompt)
	}
	tools := strings.Split(flagValue(t, call.args, "--allowedTools"), ",")
	if !slices.Contains(tools, "Edit") || !slices.Contains(tools, "mcp__schematicx__finish") {
		t.Errorf("--allowedTools = %q, want the station's Edit and finish", tools)
	}
	if slices.Contains(call.args, "--model") {
		t.Errorf("args %q hold --model, want none", call.args)
	}
}

func TestRunOnce_StoresAScheduledItemsIssueEntryWithItsTitleAndNoLabel(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1 and a claude that calls finish
	f := newScheduledFixture(t)
	fakeClaude(t, f.runner, "")

	// When the runner runs it
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then its issue entry holds the title, no body and no label
	issues := entriesOfKind(t, detail(t, f.store), run.KindIssue)
	want := map[string]string{"title": "Sweep stale branches", "body": "", "label": "", "at": "2026-12-16T09:00:00Z"}
	if diff := cmp.Diff([]map[string]string{want}, issues); diff != "" {
		t.Errorf("issue entries (-want +got):\n%s", diff)
	}
}

func TestFinish_RefusesAScheduledItemsFinishWithoutASummary(t *testing.T) {
	t.Parallel()

	// Given a scheduled G-1 and a claude that calls finish without a summary, then finishes properly
	f := newScheduledFixture(t)
	out := filepath.Join(t.TempDir(), "answer")
	fakeClaudeStream(t, f.runner, "success.jsonl", `finish '{"short":"swept"}' '`+out+"'\nfinish_ok")

	// When the runner runs it
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the first finish is refused asking for a summary
	answer := readToolAnswer(t, out)
	if !answer.IsError || !strings.Contains(answer.Content[0].Text, "summary must say") {
		t.Errorf("answer = %+v, want isError containing %q", answer, "summary must say")
	}
}

func TestRunOnce_FailsAScheduledItemsRunAsAnIssueItems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		limit  time.Duration
		stream string
		script string
		want   string
	}{
		{
			name: "AtTheTimeLimit", limit: 200 * time.Millisecond, stream: "success.jsonl", script: "exec sleep 30",
			want: "stopped at the time limit of 200ms",
		},
		{name: "WhenClaudeCrashes", stream: "success.jsonl", script: "exit 3", want: "claude exited with code 3"},
		{
			name: "WhenTheAgentEndsWithoutFinish", stream: "success.jsonl", script: "",
			want: "the agent ended its turn without calling finish",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given a scheduled G-1 and a claude that runs the case's script, then prints its stream
			f := newScheduledFixture(t)
			f.runner.Definition.Current().Factories[0].Stations[0].TimeLimit = tt.limit
			fakeClaudeStream(t, f.runner, tt.stream, tt.script)

			// When the runner runs it
			runOnceWithin(t, f, 5*time.Second)

			// Then the run is failed with the case's reason
			d := detail(t, f.store)
			if d.Run == nil || d.Run.Status != run.Failed || d.Run.FailureReason != tt.want {
				t.Errorf("run = %+v, want failed with %q", d.Run, tt.want)
			}
		})
	}
}
