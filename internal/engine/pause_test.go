package engine_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/gitremote"
	"github.com/schematicx/schematicx/internal/sqlite"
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

// runOncePausedMidway runs the engine once, pausing it while the agent waits at gate, and returns RunOnce's error.
func runOncePausedMidway(t *testing.T, f fixture, gate pauseGate) error {
	t.Helper()
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	if _, err := os.ReadFile(gate.started); err != nil {
		t.Fatalf("wait for the agent: %v", err)
	}
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := os.WriteFile(gate.proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the agent go on: %v", err)
	}
	return <-ran
}

func resume(t *testing.T, f fixture) {
	t.Helper()
	if _, err := f.engine.Resume(t.Context(), now, "ops", "updated"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
}

func TestPause_LetsARunningAgentFinishButHoldsTheNextStationsRunUntilResume(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which leads to review, and a claude whose first agent waits at a gate before it finishes
	f := newFixture(t, "")
	withStations(t, f, station("build", to("review")), station("review", to(factory.End)))
	gate := newPauseGate(t)
	marker := filepath.Join(t.TempDir(), "first")
	fakeClaude(t, f.engine, "if [ ! -e '"+marker+"' ]; then touch '"+marker+"'\n"+gate.script()+"\nfi")

	// When the engine is paused while the build agent runs, and runs once more
	if err := runOncePausedMidway(t, f, gate); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	runOnce(t, f.engine)

	// Then build ended done with its result, and G-1 is at review with its run still queued
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[0].Station != "build" || runs[0].Status != factory.RunDone || runs[0].Finish.Summary == "" ||
		runs[1].Station != "review" || runs[1].Status != factory.RunQueued {
		t.Fatalf("runs = %+v, want build done with its result, then review queued", runs)
	}
	if d := detail(t, f.store); d.Item.Station != "review" {
		t.Fatalf("G-1 at %s, want at review", d.Item.Station)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.engine)

	// Then review's run started and ended done
	if d := detail(t, f.store); d.Run.Station != "review" || d.Run.Status != factory.RunDone {
		t.Errorf("G-1 latest run = %+v, want review done", d.Run)
	}
}

func TestPause_LetsARunningAgentsSpawnsRunAndResumesItWithTheirResults(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which may spawn at review, whose agent waits at a gate, then spawns two reviews and waits,
	// and finishes when resumed with their results
	f := newFixture(t, "")
	withSpawns(t, f)
	gate := newPauseGate(t)
	dir := t.TempDir()
	spawningClaude(t, f.engine, `if [ -z "$resume" ]; then
`+gate.script()+`
tool spawn '`+labelSpawnArgs+`'
tool spawn '`+docsSpawnArgs+`'
tool wait '{}'
else
printf '%s' "$prompt" > '`+dir+`/prompt'
finish_ok
fi`, reviewByMessage)

	// When the engine is paused while the build agent runs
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
	if _, paused := f.engine.Paused(); !paused {
		t.Error("the engine is not paused, want still paused")
	}
}

func TestPause_HoldsAWorkItemAPassListedBeforeThePause(t *testing.T) {
	t.Parallel()

	// Given G-1 without a run, and a store whose listing of waiting work items blocks until the test lets it go on
	listed, proceed := make(chan struct{}), make(chan struct{})
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.listWaitingWorkItems = func(ctx context.Context) ([]factory.WorkItem, error) {
			items, err := fs.Store.ListWaitingWorkItems(ctx)
			close(listed)
			<-proceed
			return items, err
		}
	})
	fakeClaude(t, f.engine, "")

	// When a pass lists G-1, the engine is paused, and the pass goes on
	ran := make(chan error, 1)
	go func() { ran <- f.engine.RunOnce(t.Context()) }()
	<-listed
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	close(proceed)
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then G-1 has no run
	if runs := runsOfG1(t, f); len(runs) != 0 {
		t.Errorf("runs = %+v, want none", runs)
	}
}

func TestAdmit_CallsNothingWhilePausedAndReportsItAdmittedNothing(t *testing.T) {
	t.Parallel()

	// Given a paused engine
	f := newFixture(t, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When admitting a start
	called := false
	admitted, err := f.engine.Admit(func() error { called = true; return nil })

	// Then the start was not called and nothing was admitted
	if err != nil || admitted || called {
		t.Errorf("Admit = %v, %v and called %v, want false, nil and not called", admitted, err, called)
	}
}

func TestPause_HoldsARetriedWorkItemUntilResume(t *testing.T) {
	t.Parallel()

	// Given G-1 whose first run failed, a claude that fails only on its first call, and a paused engine
	f := newFixture(t, "")
	failFirstClaude(t, f.engine)
	runOnce(t, f.engine)
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When retrying G-1 and running once
	if err := f.engine.Retry(t.Context(), "G", 1, "", nil); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	runOnce(t, f.engine)

	// Then the new run stays queued
	if d := detail(t, f.store); d.Run.Status != factory.RunQueued {
		t.Fatalf("G-1 run = %+v, want queued", d.Run)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.engine)

	// Then the new run ends done
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}

func TestPause_HoldsAReplyToAMainLineAgentUntilResume(t *testing.T) {
	t.Parallel()

	// Given G-1 whose agent asked the person and waits, a claude that finishes when resumed, and a paused engine
	f := newFixture(t, "")
	withAskPerson(f)
	resumableClaude(t, f.engine, "finish_ok")
	parkG1(t, f)
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When the person replies and the engine runs once
	if err := f.engine.Reply(t.Context(), "G", 1, "implement", 1, "Blue.", nil); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	runOnce(t, f.engine)

	// Then the run still waits
	if d := detail(t, f.store); d.Run.Status != factory.RunWaiting {
		t.Fatalf("G-1 run = %+v, want waiting", d.Run)
	}

	// When resuming and running once
	resume(t, f)
	runOnce(t, f.engine)

	// Then the run is resumed and ends done
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}

// factoryEvents lists every factory event stored, newest first.
func factoryEvents(t *testing.T, s *sqlite.Store) []factory.PauseEvent {
	t.Helper()
	events, _, err := s.FactoryEvents(t.Context(), nil, 100)
	if err != nil {
		t.Fatalf("FactoryEvents: %v", err)
	}
	return events
}

func TestPause_RefusesASecondPauseAndKeepsTheFirst(t *testing.T) {
	t.Parallel()

	// Given an engine paused by ops for updating
	f := newFixture(t, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When pausing again
	err := f.engine.Pause(t.Context(), now.Add(time.Hour), "other", "again")

	// Then it answers ErrAlreadyPaused and the first pause stays
	if !errors.Is(err, engine.ErrAlreadyPaused) {
		t.Errorf("Pause = %v, want ErrAlreadyPaused", err)
	}
	got, paused := f.engine.Paused()
	if diff := cmp.Diff(engine.Pause{Since: now.UTC(), Connection: "ops", Reason: "updating"}, got); !paused || diff != "" {
		t.Errorf("pause (paused %v) (-want +got):\n%s", paused, diff)
	}
}

func TestPause_StoresAPausedEventWithTheConnectionAndReason(t *testing.T) {
	t.Parallel()

	// Given an engine that is not paused
	f := newFixture(t, "")

	// When ops pauses it for updating
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// Then one paused event by ops for updating is stored
	want := []factory.PauseEvent{{At: now.UTC(), Kind: factory.FactoryPaused, Connection: "ops", Reason: "updating"}}
	if diff := cmp.Diff(want, factoryEvents(t, f.store)); diff != "" {
		t.Errorf("factory events (-want +got):\n%s", diff)
	}
}

func TestPause_ARefusedPauseStoresNoEvent(t *testing.T) {
	t.Parallel()

	// Given an engine paused by ops for updating
	f := newFixture(t, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When pausing again
	_ = f.engine.Pause(t.Context(), now.Add(time.Hour), "other", "again")

	// Then only the first paused event is stored
	want := []factory.PauseEvent{{At: now.UTC(), Kind: factory.FactoryPaused, Connection: "ops", Reason: "updating"}}
	if diff := cmp.Diff(want, factoryEvents(t, f.store)); diff != "" {
		t.Errorf("factory events (-want +got):\n%s", diff)
	}
}

func TestPause_AFailingStoreLeavesTheFactoryNotPaused(t *testing.T) {
	t.Parallel()

	// Given an engine whose store fails to add a factory event
	failure := errors.New("disk full")
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addFactoryEvent = func(context.Context, factory.PauseEvent) error { return failure }
	})

	// When pausing it
	err := f.engine.Pause(t.Context(), now, "ops", "updating")

	// Then it answers the store's error and the engine is not paused
	if !errors.Is(err, failure) {
		t.Errorf("Pause = %v, want %v", err, failure)
	}
	if _, paused := f.engine.Paused(); paused {
		t.Error("the engine is paused, want not paused")
	}
}

func TestResume_StoresAResumedEventWithTheConnectionAndReason(t *testing.T) {
	t.Parallel()

	// Given an engine paused by ops
	f := newFixture(t, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When laptop resumes it an hour later
	if _, err := f.engine.Resume(t.Context(), now.Add(time.Hour), "laptop", "updated"); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	// Then a resumed event by laptop is stored after the paused one
	want := []factory.PauseEvent{
		{At: now.Add(time.Hour).UTC(), Kind: factory.FactoryResumed, Connection: "laptop", Reason: "updated"},
		{At: now.UTC(), Kind: factory.FactoryPaused, Connection: "ops", Reason: "updating"},
	}
	if diff := cmp.Diff(want, factoryEvents(t, f.store)); diff != "" {
		t.Errorf("factory events (-want +got):\n%s", diff)
	}
}

func TestResume_ReturnsThePauseItEnds(t *testing.T) {
	t.Parallel()

	// Given an engine paused by ops at now
	f := newFixture(t, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// When laptop resumes it an hour later
	ended, err := f.engine.Resume(t.Context(), now.Add(time.Hour), "laptop", "updated")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}

	// Then it returns ops's pause from now
	want := engine.Pause{Since: now.UTC(), Connection: "ops", Reason: "updating"}
	if diff := cmp.Diff(want, ended); diff != "" {
		t.Errorf("ended pause (-want +got):\n%s", diff)
	}
}

func TestResume_RefusesAnEngineThatIsNotPausedAndStoresNoEvent(t *testing.T) {
	t.Parallel()

	// Given an engine that is not paused
	f := newFixture(t, "")

	// When resuming
	_, err := f.engine.Resume(t.Context(), now, "ops", "updated")

	// Then it answers ErrNotPaused, the engine stays not paused and no event is stored
	if !errors.Is(err, engine.ErrNotPaused) {
		t.Errorf("Resume = %v, want ErrNotPaused", err)
	}
	if _, paused := f.engine.Paused(); paused {
		t.Error("the engine is paused, want not paused")
	}
	if events := factoryEvents(t, f.store); len(events) != 0 {
		t.Errorf("factory events = %+v, want none", events)
	}
}

func TestResume_AFailingStoreKeepsThePause(t *testing.T) {
	t.Parallel()

	// Given an engine paused by ops whose store then fails to add a factory event
	failure := errors.New("disk full")
	failing := false
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.addFactoryEvent = func(ctx context.Context, e factory.PauseEvent) error {
			if failing {
				return failure
			}
			return fs.Store.AddFactoryEvent(ctx, e)
		}
	})
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	failing = true

	// When resuming it
	_, err := f.engine.Resume(t.Context(), now.Add(time.Hour), "ops", "updated")

	// Then it answers the store's error and the pause stays
	if !errors.Is(err, failure) {
		t.Errorf("Resume = %v, want %v", err, failure)
	}
	if _, paused := f.engine.Paused(); !paused {
		t.Error("the engine is not paused, want the pause kept")
	}
}

func TestRecover_AnEngineRestartedOnThePausedDatabaseIsNotPausedAndStartsTheQueuedWork(t *testing.T) {
	t.Parallel()

	// Given G-1 without a run, held by a paused engine through one pass, and a claude that finishes
	f := newFixture(t, "")
	fakeClaude(t, f.engine, "")
	if err := f.engine.Pause(t.Context(), now, "ops", "updating"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	runOnce(t, f.engine)

	// When a new engine on a newly opened store of the same database recovers and runs once
	s, err := sqlite.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	restarted := &engine.Engine{
		Store: s, Definition: f.engine.Definition, Repos: f.engine.Repos, Home: f.engine.Home,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: f.engine.Now, ClaudeCommand: f.engine.ClaudeCommand,
		Remote: gitremote.Git{},
	}
	serveMCP(t, s, restarted)
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	_, paused := restarted.Paused()
	runOnce(t, restarted)

	// Then it is not paused, and G-1's run started and ended done
	if paused {
		t.Error("the restarted engine is paused, want not paused")
	}
	if d := detail(t, f.store); d.Run.Status != factory.RunDone {
		t.Errorf("G-1 run = %+v, want done", d.Run)
	}
}

func TestPaused_ANewEngineIsNotPaused(t *testing.T) {
	t.Parallel()

	// Given a newly made engine
	f := newFixture(t, "")

	// When asking whether it is paused
	_, paused := f.engine.Paused()

	// Then it is not
	if paused {
		t.Error("a new engine is paused, want not paused")
	}
}
