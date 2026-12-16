package run_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/definition"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/workitem"
)

const (
	spawnArgs = `{"station":"review","title":"Review the label","message":"Check that <b> reads well."}`
	// approvedArgs are the finish arguments of a spawned review agent that approves.
	approvedArgs = `{"outcome":"approved","summary":"The label reads well.","short":"approved the label"}`
	spawnedText  = `Spawned an agent at Review for "Review the label" on branch ` + branch +
		`. Go on with your own work; call wait when you need its result.`
)

// withSpawns makes f's factory a build station that may spawn at review and ends, and a review station whose outcomes
// approved and changes lead to end and build, with G-1 waiting at build.
func withSpawns(t *testing.T, f fixture) {
	t.Helper()
	withStations(t, f,
		definition.Station{Name: "build", Next: to(run.End), Spawns: []string{"review"}},
		definition.Station{Name: "review", Next: definition.Next{
			Outcomes: map[string]string{"approved": run.End, "changes": "build"},
		}},
	)
}

// spawningClaude puts a claude first on PATH that runs spawned when its prompt holds a spawn message and spawner
// otherwise, then prints the recorded successful stream.
func spawningClaude(t *testing.T, spawner, spawned string) {
	t.Helper()
	fakeClaudeStream(t, "success.jsonl", "case \"$prompt\" in\n*'<spawn_message>'*)\n"+spawned+"\n;;\n*)\n"+spawner+
		"\n;;\nesac")
}

func runsOfG1(t *testing.T, f fixture) []run.Run {
	t.Helper()
	runs, err := f.store.Runs(t.Context(), "G", 1)
	if err != nil {
		t.Fatalf("runs of G-1: %v", err)
	}
	return runs
}

func TestSpawn_StartsASpawnedRunAtTheStationThatFinishesDoneWithItsOutcome(t *testing.T) {
	// Given G-1 at build, which may spawn at review, a build agent that spawns a review and finishes, and a review
	// agent that keeps its prompt and finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	dir := t.TempDir()
	spawnOut, finishOut, prompt := filepath.Join(dir, "spawn"), filepath.Join(dir, "finish"), filepath.Join(dir, "prompt")
	spawningClaude(t,
		"tool spawn '"+spawnArgs+"' '"+spawnOut+"'\nfinish_ok",
		"printf '%s' \"$prompt\" > '"+prompt+"'\nfinish '"+approvedArgs+"' '"+finishOut+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then spawn answers the success text, a review run numbered 1 spawned by Build 1 one level deep with the title ran
	// on a prompt holding the escaped message and no handoff, and it ended done with its outcome
	if answer := readToolAnswer(t, spawnOut); answer.IsError || answer.Content[0].Text != spawnedText {
		t.Errorf("spawn answer = %+v, want %q", answer, spawnedText)
	}
	if answer := readToolAnswer(t, finishOut); answer.IsError ||
		answer.Content[0].Text != "Done. Your result goes back to Build (1)." {
		t.Errorf("spawned finish answer = %+v, want that the result goes back to Build (1)", answer)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 2 {
		t.Fatalf("runs = %+v, want the build run and the spawned review run", runs)
	}
	got := runs[1]
	want := run.Run{
		Station: "review", Number: 1, Status: run.Done,
		Finish:    run.Finish{Summary: "The label reads well.", Short: "approved the label", Outcome: "approved"},
		SpawnedBy: &run.SpawnedBy{RunID: runs[0].ID, Station: "build", Number: 1}, SpawnTitle: "Review the label",
		Depth: 1,
	}
	got = run.Run{
		Station: got.Station, Number: got.Number, Status: got.Status, Finish: got.Finish, SpawnedBy: got.SpawnedBy,
		SpawnTitle: got.SpawnTitle, Depth: got.Depth,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("spawned run (-want +got):\n%s", diff)
	}
	data, err := os.ReadFile(prompt)
	if err != nil {
		t.Fatalf("the spawned agent kept no prompt: %v", err)
	}
	block := "<spawn_message>\nCheck that &lt;b&gt; reads well.\n</spawn_message>"
	if text := string(data); !strings.Contains(text, block) || strings.Contains(text, "<handoff>") {
		t.Errorf("spawned prompt = %q, want the block %q and no handoff", text, block)
	}
}

func TestSpawn_LeavesTheWorkItemOnItsMainLineWhileAndAfterTheSpawnRuns(t *testing.T) {
	// Given G-1 at build with a labeler, a build agent that spawns a review and finishes, and a review agent that says
	// it started and waits for the test before it finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	labels := &fakeLabeler{}
	f.runner.Labels = labels
	dir := t.TempDir()
	started, proceed := filepath.Join(dir, "started"), filepath.Join(dir, "proceed")
	for _, fifo := range []string{started, proceed} {
		if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
			t.Fatalf("mkfifo: %v\n%s", err, out)
		}
	}
	spawningClaude(t,
		"tool spawn '"+spawnArgs+"'\nfinish_ok",
		"echo started > '"+started+"'\ncat '"+proceed+"' > /dev/null\nfinish '"+approvedArgs+"'")

	// When the runner runs once, looking at G-1 while the spawned agent runs
	ran := make(chan error, 1)
	go func() { ran <- f.runner.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(started); err != nil {
		t.Fatalf("wait for the spawned agent: %v", err)
	}
	during := detail(t, f.store)
	if err := os.WriteFile(proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the spawned agent go on: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 stays at build with Build 1 as its run during and after the spawn, and the only label calls are those
	// of Build's own finish
	after := detail(t, f.store)
	for when, d := range map[string]struct {
		station string
		run     *run.Run
	}{"during": {during.Item.Station, during.Run}, "after": {after.Item.Station, after.Run}} {
		if d.station != "build" || d.run == nil || d.run.Station != "build" || d.run.Number != 1 {
			t.Errorf("%s the spawn, G-1 at %s with run %+v; want at build with Build 1's run", when, d.station, d.run)
		}
	}
	want := []string{
		"add " + workitem.DoneLabel + " to acme/widgets#7", "remove " + workitem.StationLabel("build") + " from acme/widgets#7",
	}
	if diff := cmp.Diff(want, labels.recorded()); diff != "" {
		t.Errorf("label calls (-want +got):\n%s", diff)
	}
}

func TestSpawn_RefusesBadArgumentsAndStoresNoRun(t *testing.T) {
	cases := []struct {
		name, args, want string
	}{{
		name: "a station outside spawns",
		args: `{"station":"deploy","title":"Ship it","message":"Ship the change."}`,
		want: "deploy is not a station Build may spawn at; choose one of: review, docs.",
	}, {
		name: "a blank title",
		args: `{"station":"review","title":"  ","message":"Check the label."}`,
		want: "title must name the part of the work in a few words.",
	}, {
		name: "a blank message",
		args: `{"station":"review","title":"Review the label","message":" "}`,
		want: "message must tell the spawned agent what to do.",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 at build, which may spawn at review and docs, and a build agent that calls spawn with the
			// arguments and finishes
			f := newFixture(t, "")
			withStations(t, f,
				definition.Station{Name: "build", Next: to(run.End), Spawns: []string{"review", "docs"}},
				definition.Station{Name: "review", Next: to(run.End)},
				definition.Station{Name: "docs", Next: to(run.End)},
			)
			out := filepath.Join(t.TempDir(), "spawn")
			spawningClaude(t, "tool spawn '"+tc.args+"' '"+out+"'\nfinish_ok", "finish_ok")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then spawn answers the refusal as an error and G-1 has only its build run
			if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != tc.want {
				t.Errorf("answer = %+v, want the error %q", answer, tc.want)
			}
			if runs := runsOfG1(t, f); len(runs) != 1 || runs[0].Station != "build" {
				t.Errorf("runs = %+v, want only the build run", runs)
			}
		})
	}
}

func TestSpawn_QueuesTheSpawnUntilAWorkingSlotFrees(t *testing.T) {
	// Given max_working 1, G-1 at build, a build agent that spawns a review and finishes, and a review agent that
	// finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.MaxWorking = 1
	out := filepath.Join(t.TempDir(), "spawn")
	spawningClaude(t, "tool spawn '"+spawnArgs+"' '"+out+"'\nfinish_ok", "finish '"+approvedArgs+"'")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then spawn answers that the spawn is queued until a slot frees, and the spawn ran once build's run freed it
	want := `Spawned an agent at Review for "Review the label" on branch ` + branch +
		`; it is queued until a working slot frees. Go on with your own work; call wait when you need its result.`
	if answer := readToolAnswer(t, out); answer.IsError || answer.Content[0].Text != want {
		t.Errorf("answer = %+v, want %q", answer, want)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[1].Station != "review" || runs[1].Status != run.Done {
		t.Errorf("runs = %+v, want the spawned review run done after the build run", runs)
	}
}

func TestSpawnedFinish_RefusesWhatItsResultCannotBe(t *testing.T) {
	cases := []struct {
		name, args, want string
	}{{
		name: "a blank summary",
		args: `{"outcome":"approved","summary":" ","short":"approved the label"}`,
		want: "summary must say in a sentence what you found or did",
	}, {
		name: "an outcome its station does not have",
		args: `{"outcome":"shipped","summary":"Shipped it.","short":"shipped"}`,
		want: "\"shipped\" is not an outcome of review. outcome must be exactly one of:\n" +
			"- `approved`: the ticket goes to **End**.\n- `changes`: the ticket goes to **Build**.\n" +
			"Call finish again with one of them; 2 tries left before the run fails.",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Given G-1 at build, a build agent that spawns a review and finishes, and a review agent that calls finish
			// with the arguments, then finishes approved
			f := newFixture(t, "")
			withSpawns(t, f)
			out := filepath.Join(t.TempDir(), "finish")
			spawningClaude(t, "tool spawn '"+spawnArgs+"'\nfinish_ok",
				"finish '"+tc.args+"' '"+out+"'\nfinish '"+approvedArgs+"'")

			// When the runner runs once
			if err := f.runner.RunOnce(t.Context()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}

			// Then the first finish answers the refusal as an error, and the spawned run ended with the second
			if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != tc.want {
				t.Errorf("answer = %+v, want the error %q", answer, tc.want)
			}
			runs := runsOfG1(t, f)
			if len(runs) != 2 || runs[1].Status != run.Done || runs[1].Finish.Outcome != "approved" {
				t.Errorf("runs = %+v, want the spawned review run done approved", runs)
			}
		})
	}
}
