package oversight_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/schematicx/schematicx/internal/factory"
	"github.com/schematicx/schematicx/internal/github"
	"github.com/schematicx/schematicx/internal/oversight"
	"github.com/schematicx/schematicx/internal/run"
	"github.com/schematicx/schematicx/internal/sqlite"
)

type factoryStatusAnswer struct {
	Paused        bool    `json:"paused"`
	PausedSince   *string `json:"pausedSince"`
	PausedBy      *string `json:"pausedBy"`
	PauseReason   *string `json:"pauseReason"`
	RunningAgents int     `json:"runningAgents"`
}

func factoryStatusOf(t *testing.T, s oversight.Store, runner oversight.Runner) factoryStatusAnswer {
	t.Helper()
	tools := oversight.New(s, gizmo, nil, runner, time.Now).For("My laptop", []string{"factory_status"})
	result, err := tools.Call(t.Context(), "factory_status", json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("factory_status = %+v, %v", result, err)
	}
	var got factoryStatusAnswer
	if err := json.Unmarshal([]byte(result.Text), &got); err != nil {
		t.Fatalf("decode %s: %v", result.Text, err)
	}
	return got
}

var statusAt = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

// startedRuns stores one gizmo work item per started run and answers the store and the runs, in order.
func startedRuns(t *testing.T, n int) (*sqlite.Store, []int64) {
	t.Helper()
	s, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "schematicx.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var runs []int64
	for i := range n {
		if _, err := s.InsertWorkItem(t.Context(), factory.WorkItem{
			Factory: "gizmo", Letter: "G", Repo: "acme/widgets",
			Ticket:  github.Ticket("acme/widgets", github.Issue{Number: 7 + i, CreatedAt: statusAt}, factory.InProgress),
			Title:   "Label the button",
			Station: "build", CreatedAt: statusAt,
		}); err != nil {
			t.Fatalf("insert work item: %v", err)
		}
		id, _, err := s.StartRun(t.Context(), "G", i+1, statusAt,
			newEntry(t, factory.KindMessage, factory.MessageData{Text: "Building."}))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		runs = append(runs, id)
	}
	return s, runs
}

func TestFactoryStatus_AnswersNotPausedWithoutPauseFields(t *testing.T) {
	// Given a runner that is not paused
	runner := &run.Runner{}

	// When calling factory_status
	got := factoryStatusOf(t, listed{}, runner)

	// Then it answers paused false and no pause fields
	if diff := cmp.Diff(factoryStatusAnswer{}, got); diff != "" {
		t.Errorf("answer (-want +got):\n%s", diff)
	}
}

func TestFactoryStatus_AnswersThePausesSinceConnectionAndReason(t *testing.T) {
	// Given a runner paused by ops for an update
	runner := storedRunner(t)
	if err := runner.Pause(t.Context(), statusAt, "ops", "updating"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, listed{}, runner)

	// Then it answers paused since then, by ops, for the update
	since, by, reason := "2026-12-24T09:00:00Z", "ops", "updating"
	want := factoryStatusAnswer{Paused: true, PausedSince: &since, PausedBy: &by, PauseReason: &reason}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("answer (-want +got):\n%s", diff)
	}
}

func TestFactoryStatus_CountsRunningRunsAndRunsWaitingOnSpawnsAsRunningAgents(t *testing.T) {
	// Given G-1 with a running run and G-2 whose run waits on a spawn that is still queued
	s, runs := startedRuns(t, 2)
	if _, _, err := s.SpawnRun(t.Context(), runs[1], "review", "Review it", "Check it.", statusAt); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), runs[1]); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then two agents still run
	if got.RunningAgents != 2 {
		t.Errorf("runningAgents = %d, want 2", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsNoRunningAgentsForDoneQueuedAndQuestionWaitingRuns(t *testing.T) {
	// Given G-1 with a done run, G-2 with a queued run after a done one, and G-3 whose run asks the person
	s, runs := startedRuns(t, 3)
	for _, id := range runs[:2] {
		if _, err := s.EndRun(t.Context(), id, factory.RunDone, "", statusAt); err != nil {
			t.Fatalf("end run: %v", err)
		}
	}
	if _, err := s.QueueRun(t.Context(), "G", 2, factory.RunDone, statusAt); err != nil {
		t.Fatalf("queue run: %v", err)
	}
	askThePerson(t, s, runs[2])

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then no agent runs
	if got.RunningAgents != 0 {
		t.Errorf("runningAgents = %d, want 0", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsNoRunningAgentsForASpawnerWhoseSpawnAsksThePerson(t *testing.T) {
	// Given G-1 whose run waits on a started spawn that asks the person
	s, runs := startedRuns(t, 1)
	spawn, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), runs[0]); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), spawn, statusAt); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	askThePerson(t, s, spawn)

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then no agent runs
	if got.RunningAgents != 0 {
		t.Errorf("runningAgents = %d, want 0", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsASpawnerAndItsSpawnWhileANestedSpawnRuns(t *testing.T) {
	// Given G-1 whose run waits on a spawn that itself waits on a running spawn
	s, runs := startedRuns(t, 1)
	spawn, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), runs[0]); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), spawn, statusAt); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	nested, _, err := s.SpawnRun(t.Context(), spawn, "implement", "Implement it", "Build it.", statusAt)
	if err != nil {
		t.Fatalf("nested spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), spawn); err != nil {
		t.Fatalf("park spawn on spawns: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), nested, statusAt); err != nil {
		t.Fatalf("start nested spawn: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then all three agents still run
	if got.RunningAgents != 3 {
		t.Errorf("runningAgents = %d, want 3", got.RunningAgents)
	}
}

// spawnerParkedOnAStartedSpawn is G-1 whose run waits on its one started review spawn, and that spawn's run ID.
func spawnerParkedOnAStartedSpawn(t *testing.T) (*sqlite.Store, int64) {
	t.Helper()
	s, runs := startedRuns(t, 1)
	spawn, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), runs[0]); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), spawn, statusAt); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	return s, spawn
}

func TestFactoryStatus_CountsASpawnerWhoseSpawnsHaveEndedUntilItIsCollected(t *testing.T) {
	// Given G-1 whose run waits on a spawn that has ended done and is not collected yet
	s, spawn := spawnerParkedOnAStartedSpawn(t)
	if _, err := s.EndRun(t.Context(), spawn, factory.RunDone, "", statusAt); err != nil {
		t.Fatalf("end spawn: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then the spawner counts as a running agent
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsASpawnTheReplyStartsAgainAndItsSpawner(t *testing.T) {
	// Given G-1 whose run waits on a spawn that asked the person, who replied
	s, spawn := spawnerParkedOnAStartedSpawn(t)
	askThePerson(t, s, spawn)
	reply := newEntry(t, factory.KindReply, factory.ReplyData{Text: "Blue.", At: "2026-12-16T09:00:00Z"})
	if _, _, err := s.ReplyToRun(t.Context(), "G", 1, "review", 1, reply, "Blue.", nil); err != nil {
		t.Fatalf("reply: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then the spawn and its spawner count as running agents
	if got.RunningAgents != 2 {
		t.Errorf("runningAgents = %d, want 2", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsAQueuedSpawnWhoseSpawnerFailed(t *testing.T) {
	// Given G-1 whose run queued a spawn and then failed before waiting on it
	s, runs := startedRuns(t, 1)
	if _, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runs[0], factory.RunFailed, "crashed", statusAt); err != nil {
		t.Fatalf("end spawner: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then the queued spawn counts as a running agent, as it still starts
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsARetriedSpawnerThatWaitsOnTheFailedRunsRunningSpawn(t *testing.T) {
	// Given G-1 whose run started a spawn and failed, and whose retry, the same agent, now waits on that spawn
	s, runs := startedRuns(t, 1)
	spawn, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), spawn, statusAt); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	if _, err := s.EndRun(t.Context(), runs[0], factory.RunFailed, "crashed", statusAt); err != nil {
		t.Fatalf("end spawner: %v", err)
	}
	if _, err := s.QueueRetry(t.Context(), "G", 1, runs[0], statusAt, nil, "", nil); err != nil {
		t.Fatalf("queue retry: %v", err)
	}
	retry, _, err := s.StartRun(t.Context(), "G", 1, statusAt,
		newEntry(t, factory.KindMessage, factory.MessageData{Text: "Again."}))
	if err != nil {
		t.Fatalf("start retry: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), retry); err != nil {
		t.Fatalf("park retry on spawns: %v", err)
	}

	// When calling factory_status
	got := factoryStatusOf(t, s, &run.Runner{})

	// Then the running spawn and the retry waiting on it both count
	if got.RunningAgents != 2 {
		t.Errorf("runningAgents = %d, want 2", got.RunningAgents)
	}
}

// turnsRunner is a runner whose agents' turns for the runs in active have not exited.
type turnsRunner struct {
	*run.Runner
	active []int64
}

func (r turnsRunner) ActiveRuns() []int64 { return r.active }

func TestFactoryStatus_CountsARunParkedOnAQuestionWhileItsTurnHasNotExited(t *testing.T) {
	// Given G-1 whose run asks the person, and whose agent's turn has not exited yet
	s, runs := startedRuns(t, 1)
	askThePerson(t, s, runs[0])
	runner := turnsRunner{Runner: &run.Runner{}, active: runs}

	// When calling factory_status
	got := factoryStatusOf(t, s, runner)

	// Then its agent still runs
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}

func TestFactoryStatus_CountsARunningRunWithAnActiveTurnOnce(t *testing.T) {
	// Given G-1 with a running run whose agent's turn is active
	s, runs := startedRuns(t, 1)
	runner := turnsRunner{Runner: &run.Runner{}, active: runs}

	// When calling factory_status
	got := factoryStatusOf(t, s, runner)

	// Then one agent runs
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}

// laterTurnsRunner answers each ActiveRuns call with the next of turns, then with the last one.
type laterTurnsRunner struct {
	*run.Runner
	turns [][]int64
	calls *int
}

func (r laterTurnsRunner) ActiveRuns() []int64 {
	i := min(*r.calls, len(r.turns)-1)
	*r.calls++
	return r.turns[i]
}

func TestFactoryStatus_CountsASpawnWhoseTurnStartsAndParksWhileTheCountIsRead(t *testing.T) {
	// Given G-1 parked on a spawn that asks the person, whose turn registers only after the first read of the turns
	s, runs := startedRuns(t, 1)
	spawn, _, err := s.SpawnRun(t.Context(), runs[0], "review", "Review it", "Check it.", statusAt)
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := s.ParkRunOnSpawns(t.Context(), runs[0]); err != nil {
		t.Fatalf("park on spawns: %v", err)
	}
	if err := s.StartQueuedSpawn(t.Context(), spawn, statusAt); err != nil {
		t.Fatalf("start spawn: %v", err)
	}
	askThePerson(t, s, spawn)
	runner := laterTurnsRunner{Runner: &run.Runner{}, turns: [][]int64{{}, {spawn}}, calls: new(int)}

	// When calling factory_status
	got := factoryStatusOf(t, s, runner)

	// Then the spawn's agent still runs
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}

func TestFactoryStatus_DoesNotCountATurnThatExitedWhileTheCountWasRead(t *testing.T) {
	// Given G-1 whose run ended and G-2 whose run runs, where G-1's turn is active only at the first read of the turns
	s, runs := startedRuns(t, 2)
	if _, err := s.EndRun(t.Context(), runs[0], factory.RunDone, "", statusAt); err != nil {
		t.Fatalf("end run: %v", err)
	}
	turns := [][]int64{{runs[0]}, {runs[1]}, {runs[1]}}
	runner := laterTurnsRunner{Runner: &run.Runner{}, turns: turns, calls: new(int)}

	// When calling factory_status
	got := factoryStatusOf(t, s, runner)

	// Then only G-2's agent runs
	if got.RunningAgents != 1 {
		t.Errorf("runningAgents = %d, want 1", got.RunningAgents)
	}
}
