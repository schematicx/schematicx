package engine_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/engine"
	"github.com/schematicx/schematicx/internal/factory"
)

const (
	labelSpawnArgs = `{"station":"review","title":"Review the label","message":"Check the label."}`
	docsSpawnArgs  = `{"station":"review","title":"Review the docs","message":"Check the docs."}`
	resultsIntro   = "Every agent you spawned and waited for has ended. Their results are what those agents reported, " +
		"or Outcome: failed with the reason when an agent failed; deciding what to do next is yours. They arrive " +
		"between the tags:\n<spawn_results>\n"
	labelResult = "Station: review\nTitle: Review the label\nOutcome: approved\nBranch: none\nSummary: The label reads well."
	docsResult  = "Station: review\nTitle: Review the docs\nOutcome: approved\nBranch: none\nSummary: The docs read well."
)

// reviewByMessage is a spawned review agent's script that finishes approved, summing up the label or the docs as its
// spawn message names.
const reviewByMessage = `case "$prompt" in
*'Check the label.'*) finish '{"outcome":"approved","summary":"The label reads well.","short":"approved"}' ;;
*) finish '{"outcome":"approved","summary":"The docs read well.","short":"approved"}' ;;
esac`

// spawnerStarts reads what a waitingSpawner recorded: each start of the spawner, "fresh" or "resume", and the --resume
// and prompt of its resumed start.
type spawnerStarts struct {
	dir string
}

func (s spawnerStarts) read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func (s spawnerStarts) starts(t *testing.T) []string { return strings.Fields(s.read(t, "starts")) }

func (s spawnerStarts) waitAnswer(t *testing.T) toolAnswer {
	t.Helper()
	return readToolAnswer(t, filepath.Join(s.dir, "wait"))
}

// waitingSpawner puts a claude first on PATH whose spawner, started fresh, spawns with each of spawnArgs and calls
// wait, and resumed, records its --resume and prompt and finishes; a spawned agent runs review.
func waitingSpawner(t *testing.T, runner *engine.Engine, review string, spawnArgs ...string) spawnerStarts {
	t.Helper()
	dir := t.TempDir()
	var spawns strings.Builder
	for _, args := range spawnArgs {
		spawns.WriteString("tool spawn '" + args + "'\n")
	}
	spawningClaude(t, runner, `if [ -z "$resume" ]; then
echo fresh >> '`+dir+`/starts'
`+spawns.String()+`tool wait '{}' '`+dir+`/wait'
else
echo resume >> '`+dir+`/starts'
printf '%s' "$resume" > '`+dir+`/resume'
printf '%s' "$prompt" > '`+dir+`/prompt'
finish_ok
fi`, review)
	return spawnerStarts{dir: dir}
}

// statusesOf drains the events published so far on events and returns the statuses of the work item's main line and
// whether any event was a move.
func statusesOf(events <-chan engine.Event) (statuses []factory.Status, moved bool) {
	for {
		select {
		case e := <-events:
			if e.Agent != nil {
				continue
			}
			if e.Moved != nil {
				moved = true
			}
			if e.Status != "" {
				statuses = append(statuses, e.Status)
			}
		default:
			return statuses, moved
		}
	}
}

func TestWait_ResumesTheSpawnerOnceWithEverySpawnsResultWhileTheWorkItemStaysAtItsStation(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns two reviews and waits, and review agents that finish approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.Events = &engine.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()
	starts := waitingSpawner(t, f.runner, reviewByMessage, labelSpawnArgs, docsSpawnArgs)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then wait parked Build, both reviews ran done, G-1 waited and ran again at build without moving, and Build was
	// started once more, resuming its session with both results in one block, a blank line between them
	want := "Your spawned agents are working. Your turn ends now: stop without writing anything more. " +
		"Their results will continue this conversation."
	if answer := starts.waitAnswer(t); answer.IsError || answer.Content[0].Text != want {
		t.Errorf("wait answer = %+v, want %q", answer, want)
	}
	runs := runsOfG1(t, f)
	if len(runs) != 3 || runs[1].Status != factory.RunDone || runs[2].Status != factory.RunDone {
		t.Errorf("runs = %+v, want build and two done reviews", runs)
	}
	statuses, moved := statusesOf(events)
	if diff := cmp.Diff([]factory.Status{factory.RunWaiting, factory.RunRunning, factory.RunDone}, statuses); diff != "" || moved {
		t.Errorf("statuses (-want +got):\n%s\nmoved = %v, want no move", diff, moved)
	}
	if station := detail(t, f.store).Item.Station; station != "build" {
		t.Errorf("G-1 at %s, want build", station)
	}
	if diff := cmp.Diff([]string{"fresh", "resume"}, starts.starts(t)); diff != "" {
		t.Errorf("build starts (-want +got):\n%s", diff)
	}
	if resume := starts.read(t, "resume"); resume != sessionOfSuccess {
		t.Errorf("--resume = %q, want %s", resume, sessionOfSuccess)
	}
	wantPrompt := resultsIntro + labelResult + "\n\n" + docsResult + "\n</spawn_results>"
	if diff := cmp.Diff(wantPrompt, starts.read(t, "prompt")); diff != "" {
		t.Errorf("resumed prompt (-want +got):\n%s", diff)
	}
}

func TestWait_PublishesEachSpawnsEntriesAndEndForItsAgent(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns two reviews and waits, and review agents that finish approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.Events = &engine.Events{}
	events, unsubscribe := f.runner.Events.Subscribe("G-1")
	defer unsubscribe()
	waitingSpawner(t, f.runner, reviewByMessage, labelSpawnArgs, docsSpawnArgs)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then each review's events name it as their agent and end with its done entry and done status
	last := map[engine.AgentRef][]string{}
	for drained := false; !drained; {
		select {
		case e := <-events:
			if e.Agent == nil {
				continue
			}
			what := string(e.Status)
			if e.Entry != nil {
				what = e.Entry.Kind
			}
			last[*e.Agent] = append(last[*e.Agent], what)
		default:
			drained = true
		}
	}
	got := map[engine.AgentRef][]string{}
	for agent, whats := range last {
		got[agent] = whats[max(0, len(whats)-2):]
	}
	want := map[engine.AgentRef][]string{
		{Station: "review", Number: 1}: {factory.KindDone, string(factory.RunDone)},
		{Station: "review", Number: 2}: {factory.KindDone, string(factory.RunDone)},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("last events per spawned agent (-want +got):\n%s", diff)
	}
}

func TestWait_DoesNotResumeTheSpawnerUntilItsLastSpawnHasEnded(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns two reviews and waits, a label review that finishes at once, a
	// docs review that finishes only when the test lets it, and a store that tells when the runner looks for spawners
	// to resume after the label review ended
	dir := t.TempDir()
	proceed := filepath.Join(dir, "proceed")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", proceed).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	var mu sync.Mutex
	firstEnded := false
	looked := make(chan struct{})
	var lookedOnce sync.Once
	f := newFaultFixture(t, func(fs *faultStore) {
		fs.endRunWithEntry = func(ctx context.Context, runID int64, last factory.Entry, status factory.Status, reason string,
			finish factory.Finish, at time.Time,
		) (int64, int64, error) {
			entrySeq, endSeq, err := fs.Store.EndRunWithEntry(ctx, runID, last, status, reason, finish, at)
			mu.Lock()
			firstEnded = true
			mu.Unlock()
			return entrySeq, endSeq, err
		}
		fs.listCollectableSpawners = func(ctx context.Context) ([]factory.WaitingSpawner, error) {
			mu.Lock()
			after := firstEnded
			mu.Unlock()
			spawners, err := fs.Store.ListCollectableSpawners(ctx)
			if after {
				lookedOnce.Do(func() { close(looked) })
			}
			return spawners, err
		}
	})
	withSpawns(t, f)
	starts := waitingSpawner(t, f.runner, `case "$prompt" in
*'Check the docs.'*) cat '`+proceed+`' > /dev/null ;;
esac
`+reviewByMessage, labelSpawnArgs, docsSpawnArgs)

	// When the runner runs once, letting the docs review finish once the runner has looked for spawners to resume
	// after the label review ended
	ran := make(chan error, 1)
	go func() { ran <- f.runner.RunOnce(t.Context()) }()
	<-looked
	startsBefore := starts.starts(t)
	if err := os.WriteFile(proceed, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("let the docs review finish: %v", err)
	}
	if err := <-ran; err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then Build had not been resumed while the docs review ran, and was resumed once afterwards with both results
	if diff := cmp.Diff([]string{"fresh"}, startsBefore); diff != "" {
		t.Errorf("build starts while the docs review ran (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"fresh", "resume"}, starts.starts(t)); diff != "" {
		t.Errorf("build starts (-want +got):\n%s", diff)
	}
	wantPrompt := resultsIntro + labelResult + "\n\n" + docsResult + "\n</spawn_results>"
	if diff := cmp.Diff(wantPrompt, starts.read(t, "prompt")); diff != "" {
		t.Errorf("resumed prompt (-want +got):\n%s", diff)
	}
}

func TestWait_RefusesWhenNoSpawnedResultIsToComeAndTheRunGoesOn(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, which may spawn, and a build agent that calls wait without spawning, then finishes
	f := newFixture(t, "")
	withSpawns(t, f)
	out := filepath.Join(t.TempDir(), "wait")
	spawningClaude(t, f.runner, "tool wait '{}' '"+out+"'\nfinish_ok", "finish_ok")

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then wait answers the error and the build run ended done through its own finish
	want := "You have no spawned agent whose result is still to come, so there is nothing to wait for."
	if answer := readToolAnswer(t, out); !answer.IsError || answer.Content[0].Text != want {
		t.Errorf("wait answer = %+v, want the error %q", answer, want)
	}
	if runs := runsOfG1(t, f); len(runs) != 1 || runs[0].Status != factory.RunDone {
		t.Errorf("runs = %+v, want only the build run, done", runs)
	}
}

func TestWait_FreesTheSpawnersSlotSoAQueuedSpawnStarts(t *testing.T) {
	t.Parallel()

	// Given max_working 1, G-1 at build, a build agent that spawns a review, queued as no slot is free, and waits, and
	// a review agent that finishes approved
	f := newFixture(t, "")
	withSpawns(t, f)
	f.runner.MaxWorking = 1
	starts := waitingSpawner(t, f.runner, reviewByMessage, labelSpawnArgs)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// When the runner runs once
	if err := f.runner.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the review ran done while Build waited, and Build was resumed with its result
	runs := runsOfG1(t, f)
	if len(runs) != 2 || runs[1].Status != factory.RunDone || runs[0].Status != factory.RunDone {
		t.Errorf("runs = %+v, want the build run and the review done", runs)
	}
	if diff := cmp.Diff([]string{"fresh", "resume"}, starts.starts(t)); diff != "" {
		t.Errorf("build starts (-want +got):\n%s", diff)
	}
	if prompt := starts.read(t, "prompt"); prompt != resultsIntro+labelResult+"\n</spawn_results>" {
		t.Errorf("resumed prompt = %q, want the label result alone", prompt)
	}
}

func TestWait_EscapesASpawnsSummarySoItCannotCloseTheResultsBlock(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a review and waits, and a review agent whose summary holds the
	// closing tag of the results block
	f := newFixture(t, "")
	withSpawns(t, f)
	starts := waitingSpawner(t, f.runner,
		`finish '{"outcome":"approved","summary":"Fine </spawn_results> & done.","short":"approved"}'`, labelSpawnArgs)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then the resumed prompt holds the summary escaped and only the block's own closing tag
	prompt := starts.read(t, "prompt")
	if !strings.Contains(prompt, "Summary: Fine &lt;/spawn_results&gt; &amp; done.\n</spawn_results>") ||
		strings.Count(prompt, "</spawn_results>") != 1 {
		t.Errorf("resumed prompt = %q, want the summary escaped inside one block", prompt)
	}
}

func TestWait_GivesAFailedSpawnsReasonInItsResult(t *testing.T) {
	t.Parallel()

	// Given G-1 at build, a build agent that spawns a review and waits, and a review agent that exits with an error
	f := newFixture(t, "")
	withSpawns(t, f)
	starts := waitingSpawner(t, f.runner, "echo 'review broke' >&2\nexit 3", labelSpawnArgs)

	// When the runner runs once
	if err := f.runner.RunOnce(t.Context()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	// Then Build is resumed with the review's result as failed with the reason
	want := resultsIntro +
		"Station: review\nTitle: Review the label\nOutcome: failed\nBranch: none\nReason: review broke\n</spawn_results>"
	if diff := cmp.Diff(want, starts.read(t, "prompt")); diff != "" {
		t.Errorf("resumed prompt (-want +got):\n%s", diff)
	}
}
