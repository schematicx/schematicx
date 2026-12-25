package run_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/run"
)

// pauseGate is a pair of fifos a claude script uses to say it started and wait until the test lets it go on.
type pauseGate struct {
	started, proceed string
}

func newPauseGate(t *testing.T) pauseGate {
	t.Helper()
	dir := t.TempDir()
	g := pauseGate{started: filepath.Join(dir, "started"), proceed: filepath.Join(dir, "proceed")}
	for _, fifo := range []string{g.started, g.proceed} {
		if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
			t.Fatalf("mkfifo: %v\n%s", err, out)
		}
	}
	return g
}

// script is the shell lines that say started and wait to go on.
func (g pauseGate) script() string {
	return "echo started > '" + g.started + "'\ncat '" + g.proceed + "' > /dev/null"
}

// runOncePausedMidway runs the runner once, pausing it while the agent waits at gate, and returns RunOnce's error.
func runOncePausedMidway(t *testing.T, f fixture, gate pauseGate) error {
	t.Helper()
	ran := make(chan error, 1)
	go func() { ran <- f.runner.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(gate.started); err != nil {
		t.Fatalf("wait for the agent: %v", err)
	}
	if err := f.runner.Pause(now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := os.WriteFile(gate.proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the agent go on: %v", err)
	}
	return <-ran
}

func resume(t *testing.T, f fixture) {
	t.Helper()
	if err := f.runner.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
}

func TestPause_LetsARunningAgentFinishButHoldsTheNextStationsRunUntilResume(t *testing.T) {
	// Given G-1 at build, which leads to review, and a claude whose first agent waits at a gate before it finishes
	f := newFixture(t, "")
	withStations(t, f, station("build", to("review")), station("review", to(run.End)))
	gate := newPauseGate(t)
	marker := filepath.Join(t.TempDir(), "first")
	fakeClaude(t, "if [ ! -e '"+marker+"' ]; then touch '"+marker+"'\n"+gate.script()+"\nfi")

	// When the runner is paused while the build agent runs, and runs once more
	if err := runOncePausedMidway(t, f, gate); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runOnce(t, f.runner)

	// Then build ended done with its result, and G-1 is at review with its run still queued
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[0].Station != "build" || runs[0].Status != run.Done || runs[0].Finish.Summary == "" ||
		runs[1].Station != "review" || runs[1].Status != run.Queued {
		t.Fatalf("runs = %+v, want build done with its result, then review queued", runs)
	}
	if d := detail(t, f.store); d.Item.Station != "review" {
		t.Fatalf("G-1 at %s, want at review", d.Item.Station)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.runner)

	// Then review's run started and ended done
	if d := detail(t, f.store); d.Run.Station != "review" || d.Run.Status != run.Done {
		t.Errorf("G-1 latest run = %+v, want review done", d.Run)
	}
}

func TestPause_LetsARunningAgentsSpawnsRunAndResumesItWithTheirResults(t *testing.T) {
	// Given G-1 at build, which may spawn at review, whose agent waits at a gate, then spawns two reviews and waits,
	// and finishes when resumed with their results
	f := newFixture(t, "")
	withSpawns(t, f)
	gate := newPauseGate(t)
	dir := t.TempDir()
	spawningClaude(t, `if [ -z "$resume" ]; then
`+gate.script()+`
tool spawn '`+labelSpawnArgs+`'
tool spawn '`+docsSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/prompt'
finish_ok
fi`, reviewByMessage)

	// When the runner is paused while the build agent runs
	if err := runOncePausedMidway(t, f, gate); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then both reviews ended approved, and build was resumed with their results and ended done, still paused
	runs := runsOfG1(t, f)
	var got []string
	for _, r := range runs {
		got = append(got, r.Station+" "+string(r.Status))
	}
	if diff := cmp.Diff([]string{"build done", "review done", "review done"}, got); diff != "" {
		t.Errorf("runs (-want +got):\n%s", diff)
	}
	if prompt := readFile(t, filepath.Join(dir, "prompt")); prompt != resultsIntro+labelResult+"\n\n"+docsResult+
		"\n</spawn_results>" {
		t.Errorf("resumed prompt = %q, want both results", prompt)
	}
	if _, paused := f.runner.Paused(); !paused {
		t.Error("the runner is not paused, want still paused")
	}
}

func TestPause_HoldsARetriedWorkItemUntilResume(t *testing.T) {
	// Given G-1 whose first run failed, a claude that fails only on its first call, and a paused runner
	f := newFixture(t, "")
	failFirstClaude(t)
	runOnce(t, f.runner)
	if err := f.runner.Pause(now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When retrying G-1 and running once
	if err := f.runner.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, f.runner)

	// Then the new run stays queued
	if d := detail(t, f.store); d.Run.Status != run.Queued {
		t.Fatalf("G-1 run = %+v, want queued", d.Run)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.runner)

	// Then the new run ends done
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}

func TestPause_HoldsAReplyToAMainLineAgentUntilResume(t *testing.T) {
	// Given G-1 whose agent asked the person and waits, a claude that finishes when resumed, and a paused runner
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, "finish_ok")
	parkG1(t, f)
	if err := f.runner.Pause(now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When the person replies and the runner runs once
	if err := f.runner.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.runner)

	// Then the run still waits
	if d := detail(t, f.store); d.Run.Status != run.Waiting {
		t.Fatalf("G-1 run = %+v, want waiting", d.Run)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.runner)

	// Then the run is resumed and ends done
	if d := detail(t, f.store); d.Run.Status != run.Done {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}

func TestPause_RefusesASecondPauseAndKeepsTheFirst(t *testing.T) {
	// Given a runner paused by ops for updating
	r := &run.Runner{}
	if err := r.Pause(now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When pausing again
	err := r.Pause(now.Add(time.Hour), "other", "again")

	// Then it answers ErrAlreadyPaused and the first pause stays
	if !errors.Is(err, run.ErrAlreadyPaused) {
		t.Errorf("Pause = %v, want ErrAlreadyPaused", err)
	}
	got, paused := r.Paused()
	if diff := cmp.Diff(run.Pause{Since: now.UTC(), Connection: "ops", Reason: "updating"}, got); !paused || diff != "" {
		t.Errorf("pause (paused %v) (-want +got):\n%s", paused, diff)
	}
}

func TestResume_RefusesARunnerThatIsNotPaused(t *testing.T) {
	// Given a runner that is not paused
	r := &run.Runner{}

	// When resuming
	err := r.Resume()

	// Then it answers ErrNotPaused and the runner stays not paused
	if !errors.Is(err, run.ErrNotPaused) {
		t.Errorf("Resume = %v, want ErrNotPaused", err)
	}
	if _, paused := r.Paused(); paused {
		t.Error("the runner is paused, want not paused")
	}
}

func TestPaused_ANewRunnerIsNotPaused(t *testing.T) {
	// Given a newly made runner
	f := newFixture(t, "")

	// When asking whether it is paused
	_, paused := f.runner.Paused()

	// Then it is not
	if paused {
		t.Error("a new runner is paused, want not paused")
	}
}
